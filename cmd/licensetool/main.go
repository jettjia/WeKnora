// licensetool 是私有化交付方的授权码签发与自检工具（在开发机/交付机上运行，
// 私钥永不离开交付方环境）。
//
// 用法:
//   licensetool keygen                                   生成 Ed25519 密钥对（仅首次）
//   licensetool issue --customer X --machine-id <id> [--days 365] [--starts-in 0]
//   licensetool verify --code <授权码> [--machine-id <id>]
//
// 私钥通过环境变量 LICENSE_SIGNING_PRIVATE_KEY 提供（64 字节 hex seed，
// keygen 输出的 PRIVATE_SEED）。公钥已编译进 internal/license，换钥需重发镜像。
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/license"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "keygen":
		keygen()
	case "issue":
		issue(os.Args[2:])
	case "verify":
		verify(os.Args[2:])
	case "-h", "--help", "help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `用法:
  licensetool keygen                                   生成密钥对（仅首次）
  licensetool issue --customer X --machine-id <id> [--days 365] [--starts-in 0]
      私钥从环境变量 LICENSE_SIGNING_PRIVATE_KEY 读取（keygen 输出的 PRIVATE_SEED）
      machine-id = 客户机器上 "cat /etc/machine-id" 的原文
  licensetool verify --code <授权码> [--machine-id <id>]   用编译期公钥自检`)
}

func keygen() {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fatal("生成密钥失败: %v", err)
	}
	fmt.Println("PRIVATE_SEED（离线保管，勿入仓库/镜像）:")
	fmt.Println(hex.EncodeToString(priv))
	fmt.Println("PUBLIC_KEY（核对 internal/license/publickey.go）:")
	fmt.Println(hex.EncodeToString(pub))
	fmt.Println("导出私钥到环境变量: export LICENSE_SIGNING_PRIVATE_KEY=<PRIVATE_SEED>")
}

func issue(args []string) {
	fs := flag.NewFlagSet("issue", flag.ExitOnError)
	customer := fs.String("customer", "", "客户/项目名（必填）")
	machineID := fs.String("machine-id", "", "客户机器 /etc/machine-id 原文（必填）")
	days := fs.Int64("days", 365, "授权有效天数")
	startsIn := fs.Int64("starts-in", 0, "多少小时后生效（默认立即）")
	fs.Parse(args)

	if strings.TrimSpace(*customer) == "" || strings.TrimSpace(*machineID) == "" {
		fatal("--customer 与 --machine-id 必填")
	}
	seedHex := strings.TrimSpace(os.Getenv("LICENSE_SIGNING_PRIVATE_KEY"))
	if seedHex == "" {
		fatal("环境变量 LICENSE_SIGNING_PRIVATE_KEY 未设置（keygen 输出的 PRIVATE_SEED）")
	}
	seed, err := hex.DecodeString(seedHex)
	if err != nil {
		fatal("LICENSE_SIGNING_PRIVATE_KEY 不是合法 hex: %v", err)
	}
	var priv ed25519.PrivateKey
	switch len(seed) {
	case ed25519.PrivateKeySize: // 64 字节完整私钥（keygen 输出格式）
		priv = ed25519.PrivateKey(append(ed25519.PrivateKey{}, seed...))
	case ed25519.SeedSize: // 32 字节 seed
		priv = ed25519.NewKeyFromSeed(seed)
	default:
		fatal("LICENSE_SIGNING_PRIVATE_KEY 长度 %d 字节；应为 %d（完整私钥）或 %d（seed）的 hex",
			len(seed), ed25519.PrivateKeySize, ed25519.SeedSize)
	}

	now := time.Now()
	payload := license.Payload{
		LicenseID: fmt.Sprintf("lic-%s-%s", strings.ToLower(strings.ReplaceAll(*customer, " ", "-")), now.Format("20060102-150405")),
		Customer:  *customer,
		MachineID: license.HashMachineID(*machineID),
		NotBefore: now.Add(time.Duration(*startsIn) * time.Hour).Unix(),
		ExpiresAt: now.Add(time.Duration(*days) * 24 * time.Hour).Unix(),
		IssuedAt:  now.Unix(),
	}
	code, err := license.Encode(payload, priv)
	if err != nil {
		fatal("签发失败: %v", err)
	}

	summary, _ := json.MarshalIndent(map[string]any{
		"license_id": payload.LicenseID,
		"customer":   payload.Customer,
		"not_before": time.Unix(payload.NotBefore, 0).Format(time.RFC3339),
		"expires_at": time.Unix(payload.ExpiresAt, 0).Format(time.RFC3339),
		"days":       *days,
	}, "", "  ")
	fmt.Println(summary)
	fmt.Println("\n授权码（贴入客户 .env 的 WEKNORA_LICENSE=）:")
	fmt.Println(code)
}

func verify(args []string) {
	fs := flag.NewFlagSet("verify", flag.ExitOnError)
	code := fs.String("code", "", "待校验的授权码")
	machineID := fs.String("machine-id", "", "可选：校验机器绑定（客户机 /etc/machine-id 原文）")
	fs.Parse(args)
	if strings.TrimSpace(*code) == "" {
		fatal("--code 必填")
	}
	p, err := license.Parse(*code)
	if err != nil {
		fatal("校验失败: %v", err)
	}
	out, _ := json.MarshalIndent(map[string]any{
		"license_id": p.LicenseID,
		"customer":   p.Customer,
		"not_before": time.Unix(p.NotBefore, 0).Format(time.RFC3339),
		"expires_at": time.Unix(p.ExpiresAt, 0).Format(time.RFC3339),
		"issued_at":  time.Unix(p.IssuedAt, 0).Format(time.RFC3339),
	}, "", "  ")
	fmt.Println("签名有效 ✓")
	fmt.Println(string(out))
	if strings.TrimSpace(*machineID) != "" {
		if err := license.Verify(p, license.HashMachineID(*machineID), time.Now()); err != nil {
			fatal("机器/时间校验未通过: %v", err)
		}
		fmt.Println("机器绑定与时间窗校验通过 ✓（当前时间）")
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
