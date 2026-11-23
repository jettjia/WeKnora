package ontology

import (
	"crypto/tls"
	"testing"
)

// T1 卫生 #1 回归保护(复验报告 P3-1):出站 TLS 安全默认——默认校验证书,
// 仅显式 opt-out(ONTOLOGY_ALLOW_INSECURE_TLS=true)才跳过;旧默认倒置是事故缺口。
func TestInsecureTLSSecureByDefault(t *testing.T) {
	tests := []struct {
		name      string
		env       string
		wantInsec bool
	}{
		{"默认(未设置)校验证书", "", false},
		{"opt-out=true 才跳过", "true", true},
		{"其他值(1/TRUE/空)不跳过", "1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ONTOLOGY_ALLOW_INSECURE_TLS", tt.env)
			cfg := insecureTLS()
			if cfg.InsecureSkipVerify != tt.wantInsec {
				t.Fatalf("InsecureSkipVerify = %v, want %v", cfg.InsecureSkipVerify, tt.wantInsec)
			}
			if cfg.MinVersion != tls.VersionTLS12 {
				t.Fatalf("MinVersion = %v, want TLS1.2", cfg.MinVersion)
			}
		})
	}
}
