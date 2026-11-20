package license

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// withTestKey 生成测试密钥并临时替换验签公钥（测试结束恢复内嵌公钥），
// 使 Encode→Parse 往返不依赖编译期内嵌密钥。
func withTestKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	SetVerifyKeyForTest(priv.Public().(ed25519.PublicKey))
	t.Cleanup(func() {
		k, err := publicKey()
		if err == nil {
			SetVerifyKeyForTest(k)
		}
	})
	return priv
}

func samplePayload(expiresIn time.Duration) Payload {
	now := time.Now().Unix()
	return Payload{
		LicenseID: "lic-test-0001",
		Customer:  "测试客户",
		MachineID: HashMachineID("test-machine-id"),
		NotBefore: now - 60,
		ExpiresAt: now + int64(expiresIn.Seconds()),
		Features:  map[string]bool{"ontology": true},
		IssuedAt:  now,
	}
}

func TestEncodeParseVerifyRoundtrip(t *testing.T) {
	priv := withTestKey(t)
	code, err := Encode(samplePayload(24*time.Hour), priv)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if strings.ContainsAny(code, " \n") {
		t.Fatalf("code must be single-line: %q", code)
	}
	p, err := Parse(code)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if p.LicenseID != "lic-test-0001" || p.Customer != "测试客户" {
		t.Fatalf("payload mismatch: %+v", p)
	}
	if err := Verify(p, HashMachineID("test-machine-id"), time.Now()); err != nil {
		t.Fatalf("verify should pass: %v", err)
	}
}

func TestParseRejectsTamperedPayload(t *testing.T) {
	priv := withTestKey(t)
	code, _ := Encode(samplePayload(24*time.Hour), priv)
	parts := strings.Split(code, ".")
	// 篡改 payload：改客户名后重编码（签名不匹配）
	var p Payload
	body, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	_ = json.Unmarshal(body, &p)
	p.Customer = "别人"
	tampered, _ := json.Marshal(p)
	code2 := base64.RawURLEncoding.EncodeToString(tampered) + "." + parts[1]
	if _, err := Parse(code2); err == nil {
		t.Fatal("tampered payload must fail signature verification")
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	for _, bad := range []string{"", "not-a-license", "a.b.c", "___.___"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("parse(%q) must fail", bad)
		}
	}
}

func TestVerifyExpired(t *testing.T) {
	priv := withTestKey(t)
	p := samplePayload(24 * time.Hour)
	// 已过期但窗口本身合法：not_before < expires_at < now
	p.NotBefore = time.Now().Add(-2 * time.Hour).Unix()
	p.ExpiresAt = time.Now().Add(-1 * time.Hour).Unix()
	code, err := Encode(p, priv)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	parsed, err := Parse(code)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := Verify(parsed, HashMachineID("test-machine-id"), time.Now()); err != ErrExpired {
		t.Fatalf("want ErrExpired, got %v", err)
	}
}

func TestVerifyNotYetValid(t *testing.T) {
	priv := withTestKey(t)
	p := samplePayload(48 * time.Hour)
	p.NotBefore = time.Now().Add(24 * time.Hour).Unix()
	code, err := Encode(p, priv)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	parsed, err := Parse(code)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := Verify(parsed, HashMachineID("test-machine-id"), time.Now()); err != ErrNotYetValid {
		t.Fatalf("want ErrNotYetValid, got %v", err)
	}
}

func TestVerifyMachineMismatch(t *testing.T) {
	priv := withTestKey(t)
	code, _ := Encode(samplePayload(24*time.Hour), priv)
	parsed, _ := Parse(code)
	if err := Verify(parsed, HashMachineID("another-machine"), time.Now()); err != ErrMachineBlocked {
		t.Fatalf("want ErrMachineBlocked, got %v", err)
	}
	if err := Verify(parsed, "", time.Now()); err != ErrNoMachineID {
		t.Fatalf("want ErrNoMachineID, got %v", err)
	}
}

func TestEncodeValidation(t *testing.T) {
	priv := withTestKey(t)
	p := samplePayload(24 * time.Hour)
	p.LicenseID = ""
	if _, err := Encode(p, priv); err == nil {
		t.Fatal("empty license_id must be rejected")
	}
	p = samplePayload(24 * time.Hour)
	p.ExpiresAt = p.NotBefore - 10
	if _, err := Encode(p, priv); err == nil {
		t.Fatal("expires before not_before must be rejected")
	}
}

func TestEmbeddedPublicKeyValid(t *testing.T) {
	if _, err := publicKey(); err != nil {
		t.Fatalf("embedded public key must decode: %v", err)
	}
}

func TestHashMachineIDStable(t *testing.T) {
	a := HashMachineID("abc\n")
	b := HashMachineID("  abc  \n")
	if a != b {
		t.Fatalf("machine-id hash must trim whitespace: %q vs %q", a, b)
	}
	if a == HashMachineID("abd") {
		t.Fatal("different machine ids must hash differently")
	}
}
