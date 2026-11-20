package service

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/license"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// licenseServiceFixture 提供内存库 + 测试密钥的授权服务。
// 服务构造期读取真实 /etc/machine-id（WSL/CI 均存在）；
// 签发时直接使用 license.MachineIDHash() 作为指纹以对齐。
type licenseServiceFixture struct {
	svc  interfaces.LicenseService
	repo interfaces.LicenseRepository
	priv ed25519.PrivateKey
	hash string
	db   *gorm.DB
}

func newLicenseServiceFixture(t *testing.T) *licenseServiceFixture {
	t.Helper()
	db, err := gorm.Open(
		sqlite.Open(filepath.Join(t.TempDir(), "license.db")),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.LicenseRecord{}))

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	license.SetVerifyKeyForTest(priv.Public().(ed25519.PublicKey))
	t.Cleanup(func() {
		if k, err := license.PublicKeyForTest(); err == nil {
			license.SetVerifyKeyForTest(k)
		}
	})

	hash, err := license.MachineIDHash()
	require.NoError(t, err, "测试环境必须能读取机器指纹")

	repo := repository.NewLicenseRepository(db)
	svc := NewLicenseService(repo, nil)
	return &licenseServiceFixture{svc: svc, repo: repo, priv: priv, hash: hash, db: db}
}

// issue 用 fixture 密钥为本机签发授权码。
func (f *licenseServiceFixture) issue(t *testing.T, days int) string {
	t.Helper()
	now := time.Now()
	code, err := license.Encode(license.Payload{
		LicenseID: "lic-fixture-" + now.Format("150405.000000000"),
		Customer:  "fixture-customer",
		MachineID: f.hash,
		NotBefore: now.Add(-time.Minute).Unix(),
		ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour).Unix(),
		IssuedAt:  now.Unix(),
	}, f.priv)
	require.NoError(t, err)
	return code
}

func TestLicenseUnlicensedLocked(t *testing.T) {
	f := newLicenseServiceFixture(t)
	require.False(t, f.svc.Allowed())
	st := f.svc.Status(t.Context())
	require.Equal(t, string(license.StatusUnlicensed), st.Status)
	require.False(t, st.Licensed)
}

func TestLicenseEnvImportUnlocks(t *testing.T) {
	f := newLicenseServiceFixture(t)
	t.Setenv("WEKNORA_LICENSE", f.issue(t, 365))
	f.svc.EnsureEnvImport(t.Context())

	require.True(t, f.svc.Allowed())
	st := f.svc.Status(t.Context())
	require.Equal(t, string(license.StatusActive), st.Status)
	require.Equal(t, "fixture-customer", st.Customer)
	require.Positive(t, st.DaysLeft)
}

func TestLicenseEnvImportIdempotent(t *testing.T) {
	f := newLicenseServiceFixture(t)
	code := f.issue(t, 365)
	t.Setenv("WEKNORA_LICENSE", code)
	f.svc.EnsureEnvImport(t.Context())
	f.svc.EnsureEnvImport(t.Context()) // 同码幂等：不重复落库

	var count int64
	require.NoError(t, f.db.Model(&types.LicenseRecord{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.True(t, f.svc.Allowed())
}

func TestLicenseImportRejectsExpired(t *testing.T) {
	f := newLicenseServiceFixture(t)
	// 窗口合法但已过期的码：not_before < expires_at < now
	now := time.Now()
	expired, err := license.Encode(license.Payload{
		LicenseID: "lic-expired", Customer: "c",
		MachineID: f.hash,
		NotBefore: now.Add(-48 * time.Hour).Unix(),
		ExpiresAt: now.Add(-24 * time.Hour).Unix(),
		IssuedAt:  now.Add(-72 * time.Hour).Unix(),
	}, f.priv)
	require.NoError(t, err)
	_, ierr := f.svc.Import(t.Context(), expired)
	require.Error(t, ierr)
	require.Contains(t, ierr.Error(), "已过期")
	require.False(t, f.svc.Allowed())
}

func TestLicenseImportRejectsMachineMismatch(t *testing.T) {
	f := newLicenseServiceFixture(t)
	// 为另一台机器签发
	now := time.Now()
	code, err := license.Encode(license.Payload{
		LicenseID: "lic-other", Customer: "c",
		MachineID: license.HashMachineID("another-machine"),
		NotBefore: now.Add(-time.Minute).Unix(),
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
		IssuedAt:  now.Unix(),
	}, f.priv)
	require.NoError(t, err)
	_, ierr := f.svc.Import(t.Context(), code)
	require.Error(t, ierr)
	require.Contains(t, ierr.Error(), "不匹配")
}

func TestLicenseClockRollbackLocks(t *testing.T) {
	f := newLicenseServiceFixture(t)
	t.Setenv("WEKNORA_LICENSE", f.issue(t, 365))
	f.svc.EnsureEnvImport(t.Context())
	require.True(t, f.svc.Allowed())

	// 模拟时钟曾被拨到未来 48h：水位经服务层推进（内存+DB 同步）
	f.svc.TouchHeartbeat(t.Context(), time.Now().Add(48*time.Hour))
	// 服务重启语义：重建后从 DB 恢复水位 → 回拨判定生效
	svc2 := NewLicenseService(f.repo, nil)
	require.False(t, svc2.Allowed())
	require.Equal(t, string(license.StatusClockRollback), svc2.Status(t.Context()).Status)
}

func TestLicenseReimportKeepsWatermark(t *testing.T) {
	f := newLicenseServiceFixture(t)
	t.Setenv("WEKNORA_LICENSE", f.issue(t, 365))
	f.svc.EnsureEnvImport(t.Context())

	// 水位推进到未来 48h（回拨状态）
	f.svc.TouchHeartbeat(t.Context(), time.Now().Add(48*time.Hour))

	// 导入新码：换码不重置回拨防御
	_, ierr := f.svc.Import(t.Context(), f.issue(t, 365))
	require.NoError(t, ierr)
	require.Equal(t, string(license.StatusClockRollback), f.svc.Status(t.Context()).Status)
	require.False(t, f.svc.Allowed())
}

func TestLicenseExpiryLocksLive(t *testing.T) {
	f := newLicenseServiceFixture(t)
	// 2 秒有效期的授权：导入后立即放行，随后过期即锁（无宽限）
	now := time.Now()
	code, err := license.Encode(license.Payload{
		LicenseID: "lic-blink", Customer: "c",
		MachineID: f.hash,
		NotBefore: now.Add(-time.Minute).Unix(),
		ExpiresAt: now.Add(2 * time.Second).Unix(),
		IssuedAt:  now.Unix(),
	}, f.priv)
	require.NoError(t, err)
	_, ierr := f.svc.Import(t.Context(), code)
	require.NoError(t, ierr)
	require.True(t, f.svc.Allowed())
	time.Sleep(2100 * time.Millisecond)
	require.False(t, f.svc.Allowed())
	require.Equal(t, string(license.StatusExpired), f.svc.Status(t.Context()).Status)
}
