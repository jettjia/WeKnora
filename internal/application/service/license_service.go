package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/license"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// 时钟回拨容忍窗：当前时间早于 last_seen_max 超过该值即判定回拨并锁死。
// 留 24h 容忍 NTP 微调/时区误配，堵"改表时间续期"。
const clockRollbackTolerance = 24 * time.Hour

// lastSeenMax 的 DB 推进节流：内存每次都推进，落库至多每小时一次。
const lastSeenTouchInterval = time.Hour

// licenseService 授权门禁的状态与判定。
// 约定：Allowed() 是请求热路径——只做内存判定（无 DB/无锁升级），
// 心跳落库走独立互斥锁 + 每小时节流。
type licenseService struct {
	repo        interfaces.LicenseRepository
	audit       interfaces.AuditLogService // 可为 nil（nil 时跳过审计）
	machineHash string
	machineErr  error

	mu          sync.RWMutex
	payload     *license.Payload // 当前已验签的授权（nil = 无授权）
	code        string           // 原始授权码（便于排查）
	lastSeenMax time.Time        // 见过的最大时钟（内存态，启动时从 DB 恢复）
	lastTouchDB time.Time        // 上次心跳落库时间

	heartMu   sync.Mutex // 心跳落库专用锁（不阻塞 Allowed 读路径）
	heartLast time.Time
}

// NewLicenseService 构造授权服务（dig 绑定点）。
// 构造期读取机器指纹与 DB 现状；DB 不可用不 panic——安全默认 = 锁死。
func NewLicenseService(
	repo interfaces.LicenseRepository,
	audit interfaces.AuditLogService,
) interfaces.LicenseService {
	s := &licenseService{repo: repo, audit: audit}
	s.machineHash, s.machineErr = license.MachineIDHash()
	if s.machineErr != nil {
		logger.Errorf(context.Background(),
			"[license] machine fingerprint unavailable (%v); system will stay locked until it is readable", s.machineErr)
		return s
	}

	ctx := context.Background()
	row, err := repo.Get(ctx)
	if err != nil {
		logger.Warnf(ctx, "[license] failed to load stored license (staying locked): %v", err)
		return s
	}
	seen, err := repo.GetLastSeenMax(ctx)
	if err != nil {
		logger.Warnf(ctx, "[license] failed to load clock watermark: %v", err)
		return s
	}
	// 水位无条件信任：曾出现过"未来时钟"就该在回拨判定里咬住（宁可锁死要运维清行）
	s.lastSeenMax = seen
	s.lastTouchDB = time.Now()
	if row == nil {
		return s
	}
	p, perr := license.Parse(row.Payload)
	if perr != nil {
		logger.Warnf(ctx, "[license] stored license failed verification (staying locked): %v", perr)
		return s
	}
	s.payload = p
	s.code = row.Payload
	s.lastSeenMax = maxTime(s.lastSeenMax, row.LastSeenMax)
	logger.Infof(ctx, "[license] loaded license %s (customer=%s, expires=%s) from DB",
		p.LicenseID, p.Customer, p.ExpiresAtTime().Format(time.RFC3339))
	return s
}

// Allowed 请求热路径判定：内存读 + 时间比较，无 DB。
func (s *licenseService) Allowed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.evaluateLocked(time.Now())
}

// TouchHeartbeat 推进时钟水位（内存立即，落库每小时节流）。
// 由 HTTP 门禁与任务闸在放行路径上调用；错误的时钟回拨此处零感知（只推进不回退）。
func (s *licenseService) TouchHeartbeat(ctx context.Context, now time.Time) {
	s.mu.Lock()
	if now.After(s.lastSeenMax) {
		s.lastSeenMax = now
	}
	s.mu.Unlock()

	s.heartMu.Lock()
	defer s.heartMu.Unlock()
	if now.Sub(s.heartLast) < lastSeenTouchInterval {
		return
	}
	s.heartLast = now
	if err := s.repo.TouchLastSeenMax(ctx, now); err != nil {
		logger.Warnf(ctx, "[license] clock watermark persist failed: %v", err)
	}
}

// Status 组合判定并返回视图（顺带推进时钟水位）。
func (s *licenseService) Status(ctx context.Context) types.LicenseStatus {
	now := time.Now()
	s.mu.RLock()
	p := s.payload
	seen := s.lastSeenMax
	s.mu.RUnlock()
	s.TouchHeartbeat(ctx, now)

	st := types.LicenseStatus{}
	switch {
	case s.machineErr != nil:
		st.Status = string(license.StatusMachineUnknown)
	case p == nil:
		st.Status = string(license.StatusUnlicensed)
	case now.Before(seen.Add(-clockRollbackTolerance)):
		st.Status = string(license.StatusClockRollback)
	default:
		verr := license.Verify(p, s.machineHash, now)
		switch {
		case verr == nil:
			st.Status = string(license.StatusActive)
		case errors.Is(verr, license.ErrExpired):
			st.Status = string(license.StatusExpired)
		case errors.Is(verr, license.ErrNotYetValid):
			st.Status = string(license.StatusNotYetValid)
		case errors.Is(verr, license.ErrMachineBlocked):
			st.Status = string(license.StatusMachineMismatch)
		default:
			st.Status = string(license.StatusInvalid)
		}
	}

	st.Licensed = st.Status == string(license.StatusActive)
	if p != nil {
		st.Customer = p.Customer
		st.LicenseID = p.LicenseID
		if exp := p.ExpiresAtTime(); !exp.IsZero() {
			st.ExpiresAt = &exp
			st.DaysLeft = int(time.Until(exp).Hours() / 24)
			if st.DaysLeft < 0 {
				st.DaysLeft = -1
			}
		}
	}
	return st
}

// Import 校验并导入授权码：验签 → 指纹 → 时间窗（过期的码拒收），全过才
// 事务替换活跃授权并即时生效。替换时保留时钟水位历史（防回拨不因换码重置）。
func (s *licenseService) Import(ctx context.Context, code string) (*types.LicenseStatus, error) {
	if s.machineErr != nil {
		return nil, errors.New("机器指纹不可读，无法导入授权（检查 /etc/machine-id 挂载）")
	}
	p, err := license.Parse(code)
	if err != nil {
		s.auditReject(ctx, code, err)
		return nil, errors.New("授权码无效（签名或格式错误）")
	}
	if err := license.Verify(p, s.machineHash, time.Now()); err != nil {
		s.auditReject(ctx, code, err)
		switch {
		case errors.Is(err, license.ErrExpired):
			return nil, errors.New("授权码已过期，请向供应商获取新的授权码")
		case errors.Is(err, license.ErrNotYetValid):
			return nil, errors.New("授权码尚未生效（not_before 未到）")
		case errors.Is(err, license.ErrMachineBlocked):
			return nil, errors.New("授权码与本机指纹不匹配（授权码绑定机器，请重新签发）")
		default:
			return nil, errors.New("授权码校验失败")
		}
	}

	now := time.Now()
	s.mu.RLock()
	seen := s.lastSeenMax
	s.mu.RUnlock()
	record := &types.LicenseRecord{
		LicenseID:     p.LicenseID,
		Customer:      p.Customer,
		MachineIDHash: p.MachineID,
		Payload:       strings.TrimSpace(code),
		NotBefore:     p.NotBeforeTime(),
		ExpiresAt:     p.ExpiresAtTime(),
		Status:        string(license.StatusActive),
		InstalledAt:   now,
		LastSeenMax:   maxTime(seen, now), // 保留水位历史，换码不重置回拨防御
	}
	if err := s.repo.Replace(ctx, record); err != nil {
		return nil, errors.New("授权写入失败：" + err.Error())
	}

	s.mu.Lock()
	s.payload = p
	s.code = strings.TrimSpace(code)
	if now.After(s.lastSeenMax) {
		s.lastSeenMax = now
	}
	s.heartLast = now // 刚落库，重置节流
	s.mu.Unlock()

	logger.Infof(ctx, "[license] license %s imported (customer=%s, expires=%s)",
		p.LicenseID, p.Customer, p.ExpiresAtTime().Format(time.RFC3339))
	if s.audit != nil {
		details, _ := json.Marshal(map[string]any{
			"license_id": p.LicenseID,
			"customer":   p.Customer,
			"expires_at": p.ExpiresAtTime().Format(time.RFC3339),
		})
		_ = s.audit.Log(ctx, &types.AuditLog{
			TenantID: 0,
			Action:   types.AuditActionLicenseImported,
			Outcome:  types.AuditOutcomeSuccess,
			Details:  types.JSON(details),
		})
	}
	st := s.Status(ctx)
	return &st, nil
}

// EnsureEnvImport 启动引导：读 WEKNORA_LICENSE 幂等导入（同码跳过；不同码且
// 有效则以环境变量为准落库）。无环境变量时从 DB 恢复内存态（保持锁死或放行）。
// 全程不 panic 不阻断启动——授权问题只体现为"锁死 + 日志"。
func (s *licenseService) EnsureEnvImport(ctx context.Context) {
	code := strings.TrimSpace(os.Getenv("WEKNORA_LICENSE"))
	if code == "" {
		logger.Warnf(ctx, "[license] WEKNORA_LICENSE not set; system is LOCKED until a license is imported (env or admin settings)")
		return
	}
	p, err := license.Parse(code)
	if err != nil {
		logger.Errorf(ctx, "[license] WEKNORA_LICENSE failed verification — system stays LOCKED: %v", err)
		return
	}
	if s.machineErr != nil {
		logger.Errorf(ctx, "[license] machine fingerprint unreadable — system stays LOCKED: %v", s.machineErr)
		return
	}
	if err := license.Verify(p, s.machineHash, time.Now()); err != nil {
		logger.Errorf(ctx, "[license] WEKNORA_LICENSE not applicable to this machine/time — system stays LOCKED: %v", err)
		return
	}

	row, err := s.repo.Get(ctx)
	if err != nil {
		logger.Warnf(ctx, "[license] stored license read failed: %v", err)
		row = nil
	}
	if row != nil && row.LicenseID == p.LicenseID {
		// 同一授权码：幂等，仅恢复内存态
		s.mu.Lock()
		s.payload = p
		s.code = code
		s.mu.Unlock()
		logger.Infof(ctx, "[license] env license %s already active", p.LicenseID)
		return
	}
	if _, err := s.Import(ctx, code); err != nil {
		logger.Errorf(ctx, "[license] env license import failed — system stays LOCKED: %v", err)
		return
	}
	logger.Infof(ctx, "[license] env license imported and system UNLOCKED (license=%s)", p.LicenseID)
}

// evaluateLocked 调用方已持读锁的组合判定。
func (s *licenseService) evaluateLocked(now time.Time) bool {
	if s.payload == nil || s.machineErr != nil {
		return false
	}
	if now.Before(s.lastSeenMax.Add(-clockRollbackTolerance)) {
		return false
	}
	return license.Verify(s.payload, s.machineHash, now) == nil
}

func (s *licenseService) auditReject(ctx context.Context, code string, cause error) {
	logger.Warnf(ctx, "[license] license import rejected: %v", cause)
	if s.audit == nil {
		return
	}
	details, _ := json.Marshal(map[string]any{"reason": cause.Error()})
	_ = s.audit.Log(ctx, &types.AuditLog{
		TenantID: 0,
		Action:   types.AuditActionLicenseRejected,
		Outcome:  types.AuditOutcomeDenied,
		Details:  types.JSON(details),
	})
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
