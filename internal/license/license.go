// Package license 实现私有化部署的离线授权：Ed25519 签名的授权码、
// 机器指纹绑定与有效期校验。
//
// 形态：授权码 = base64url(payload JSON) + "." + base64url(签名)，单行字符串，
// 由交付方通过 cmd/licensetool 签发（私钥离线保管），客户在 .env 里贴
// WEKNORA_LICENSE 或由系统管理员在设置页导入。校验完全离线，不依赖外部服务。
package license

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// 判定结果状态（服务层据此返回给前端/日志）。
type Status string

const (
	StatusActive          Status = "active"
	StatusUnlicensed      Status = "unlicensed"
	StatusExpired         Status = "expired"
	StatusNotYetValid     Status = "not_yet_valid"
	StatusMachineMismatch Status = "machine_mismatch"
	StatusClockRollback   Status = "clock_rollback"
	StatusInvalid         Status = "invalid" // 格式/签名错误
	StatusMachineUnknown  Status = "machine_unknown"
)

var (
	ErrInvalidFormat  = errors.New("license: invalid code format")
	ErrBadSignature   = errors.New("license: signature verification failed")
	ErrExpired        = errors.New("license: expired")
	ErrNotYetValid    = errors.New("license: not yet valid")
	ErrMachineBlocked = errors.New("license: machine mismatch")
	ErrNoMachineID    = errors.New("license: machine fingerprint unavailable")
)

// publicKeyHex 是交付方授权签发密钥对的公钥（Ed25519，32 字节 hex）。
// 对应私钥由交付方离线保管（泄露 = 授权体系作废，需换钥重发镜像）。
const publicKeyHex = "1ff4db16d58b2b27754cc16e366e1764218b644236be44dba0422723e83df700"

func publicKey() (ed25519.PublicKey, error) {
	raw, err := decodeHex(publicKeyHex)
	if err != nil {
		return nil, fmt.Errorf("license: embedded public key invalid: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("license: embedded public key wrong size %d", len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

// 验签公钥：生产恒为内嵌公钥；仅单测可通过 SetVerifyKeyForTest 替换
// （该钩子不许出现在任何非 _test 代码里）。
var (
	verifyKeyMu sync.RWMutex
	verifyKey   ed25519.PublicKey
)

func init() {
	k, err := publicKey()
	if err != nil {
		panic(err)
	}
	verifyKey = k
}

func currentVerifyKey() ed25519.PublicKey {
	verifyKeyMu.RLock()
	defer verifyKeyMu.RUnlock()
	return verifyKey
}

// SetVerifyKeyForTest 仅供 _test 文件替换验签公钥（配合测试密钥做往返用例）。
func SetVerifyKeyForTest(pub ed25519.PublicKey) {
	verifyKeyMu.Lock()
	verifyKey = pub
	verifyKeyMu.Unlock()
}

// PublicKeyForTest 返回内嵌公钥（单测清理时恢复验签公钥用）。
func PublicKeyForTest() (ed25519.PublicKey, error) {
	return publicKey()
}

// Payload 是授权码签名覆盖的全部字段。时间用 unix 秒，签发工具写入后客户不可改。
type Payload struct {
	LicenseID string          `json:"license_id"`
	Customer  string          `json:"customer"`
	MachineID string          `json:"machine_id"`         // HashMachineID 后的 hex
	NotBefore int64           `json:"not_before"`         // unix 秒
	ExpiresAt int64           `json:"expires_at"`         // unix 秒
	Features  map[string]bool `json:"features,omitempty"` // 预留：模块级授权
	IssuedAt  int64           `json:"issued_at"`          // unix 秒
}

// HashMachineID 计算机器指纹：sha256(trim(原文)) 的 hex。
// 绑定的是宿主机 /etc/machine-id，客户复制授权码到另一台机器无法通过校验。
func HashMachineID(raw string) string {
	return hashHex([]byte(strings.TrimSpace(raw)))
}

// Encode 签发：序列化 payload 并用私钥签名，返回单行授权码。
func Encode(p Payload, priv ed25519.PrivateKey) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("license: invalid private key size")
	}
	if strings.TrimSpace(p.LicenseID) == "" || strings.TrimSpace(p.Customer) == "" {
		return "", errors.New("license: license_id and customer are required")
	}
	if p.ExpiresAt <= p.NotBefore {
		return "", errors.New("license: expires_at must be after not_before")
	}
	body, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("license: marshal payload: %w", err)
	}
	sig := ed25519.Sign(priv, body)
	return base64.RawURLEncoding.EncodeToString(body) + "." +
		base64.RawURLEncoding.EncodeToString(sig), nil
}

// Parse 解码并验签。只验证格式与签名，不校验时间窗与机器——组合校验见 Verify。
func Parse(code string) (*Payload, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrInvalidFormat
	}
	parts := strings.Split(code, ".")
	if len(parts) != 2 {
		return nil, ErrInvalidFormat
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("%w: payload base64: %v", ErrInvalidFormat, err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("%w: signature base64: %v", ErrInvalidFormat, err)
	}
	pub := currentVerifyKey()
	if !ed25519.Verify(pub, body, sig) {
		return nil, ErrBadSignature
	}
	var p Payload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("%w: payload json: %v", ErrInvalidFormat, err)
	}
	if strings.TrimSpace(p.LicenseID) == "" {
		return nil, fmt.Errorf("%w: empty license_id", ErrInvalidFormat)
	}
	return &p, nil
}

// Verify 组合校验：时间窗 + 机器指纹（签名已由 Parse 保证）。
// machineIDHash 为当前机器的指纹（HashMachineID 结果）。
func Verify(p *Payload, machineIDHash string, now time.Time) error {
	if p == nil {
		return ErrInvalidFormat
	}
	if machineIDHash == "" {
		return ErrNoMachineID
	}
	ts := now.Unix()
	if p.NotBefore > 0 && ts < p.NotBefore {
		return ErrNotYetValid
	}
	if p.ExpiresAt > 0 && ts >= p.ExpiresAt {
		return ErrExpired
	}
	if !strings.EqualFold(strings.TrimSpace(p.MachineID), strings.TrimSpace(machineIDHash)) {
		return ErrMachineBlocked
	}
	return nil
}

// ExpiresAtTime / NotBeforeTime 便捷转换（unix 秒 → time.Time，0 值表示不限制）。
func (p *Payload) ExpiresAtTime() time.Time {
	if p.ExpiresAt <= 0 {
		return time.Time{}
	}
	return time.Unix(p.ExpiresAt, 0).UTC()
}

func (p *Payload) NotBeforeTime() time.Time {
	if p.NotBefore <= 0 {
		return time.Time{}
	}
	return time.Unix(p.NotBefore, 0).UTC()
}

func decodeHex(s string) ([]byte, error) {
	return hex.DecodeString(strings.ToLower(strings.TrimSpace(s)))
}

// hashHex 通用指纹：sha256 hex。
func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
