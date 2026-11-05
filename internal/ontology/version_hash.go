package ontology

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// snapshotContentHash hashes normalized JSON, not JSONB's storage formatting.
// snap2 distinguishes it from historical raw-byte snap_ checksums. The 96-bit
// digest fits the existing varchar(32); it is a content label, not a signature.
func snapshotContentHash(raw []byte) (string, error) {
	if !json.Valid(raw) {
		return "", invalidInput("版本快照不是有效 JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber() // 不经 float64,避免大整数精度损失。
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	if err := normalizeSnapshotNumbers(&value); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(value) // map keys are sorted, whitespace removed.
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return "snap2_" + hex.EncodeToString(digest[:12]), nil
}

func normalizeSnapshotNumbers(value *any) error {
	switch v := (*value).(type) {
	case json.Number:
		normalized, err := normalizedJSONNumber(string(v))
		if err != nil {
			return err
		}
		*value = json.Number(normalized)
	case []any:
		for i := range v {
			if err := normalizeSnapshotNumbers(&v[i]); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, item := range v {
			if err := normalizeSnapshotNumbers(&item); err != nil {
				return err
			}
			v[key] = item
		}
	}
	return nil
}

// Normalizes finite JSON decimals without expansion or floating point math:
// 1000, 1e3 and 1000.00 all become 1e3. PostgreSQL numeric scale is bounded.
func normalizedJSONNumber(s string) (string, error) {
	negative := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	exponent := 0
	if at := strings.IndexAny(s, "eE"); at >= 0 {
		parsed, err := strconv.ParseInt(s[at+1:], 10, 32)
		if err != nil || parsed < -1000000 || parsed > 1000000 {
			return "", invalidInput("版本快照数值指数超出支持范围")
		}
		exponent = int(parsed)
		s = s[:at]
	}
	if at := strings.IndexByte(s, '.'); at >= 0 {
		exponent -= len(s) - at - 1
		s = s[:at] + s[at+1:]
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0", nil
	}
	digits := strings.TrimRight(s, "0")
	exponent += len(s) - len(digits)
	if negative {
		digits = "-" + digits
	}
	return fmt.Sprintf("%se%d", digits, exponent), nil
}
