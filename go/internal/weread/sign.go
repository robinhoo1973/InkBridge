package weread

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// MD5Hex is the legacy _md5_hex helper.
func MD5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// E mirrors the WeRead signer's wr_e. It accepts the same value kinds used by the
// caller: strings and integer IDs.
func E(value any) string {
	s := pythonString(value)
	h := MD5Hex(s)
	var chunks []string
	flag := "4"
	if isDigits(s) {
		flag = "3"
		for i := 0; i < len(s); i += 9 {
			end := i + 9
			if end > len(s) {
				end = len(s)
			}
			n, _ := strconv.ParseUint(s[i:end], 10, 64)
			chunks = append(chunks, strconv.FormatUint(n, 16))
		}
	} else {
		chunks = append(chunks, hex.EncodeToString([]byte(s)))
	}
	out := h[:3] + flag + "2" + h[len(h)-2:]
	parts := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		parts = append(parts, fmt.Sprintf("%02x%s", len(chunk), chunk))
	}
	out += strings.Join(parts, "g")
	if len(out) < 20 {
		out += h[:20-len(out)]
	}
	return out + MD5Hex(out)[:3]
}

// Sign mirrors the WeRead signer's wr_sign.
func Sign(query string) string {
	chars := []rune(query)
	a := uint64(0x15051505)
	b := uint64(0x15051505)
	n := len(chars)
	i := n
	for i > 1 {
		a = (a ^ ((uint64(chars[i-1]) << uint((n-i+1)%30)) & 0xffffffff)) & 0x7fffffff
		b = (b ^ ((uint64(chars[i-2]) << uint((i-1)%30)) & 0xffffffff)) & 0x7fffffff
		i -= 2
	}
	return strconv.FormatUint(a+b, 16)
}

// JSValue mirrors the reference _js_value.
func JSValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		s := strconv.FormatFloat(x, 'g', -1, 64)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		return s
	default:
		return fmt.Sprint(v)
	}
}

// SortedQuery mirrors wr_sorted_query: sorted keys, omit "s", quote values
// with only RFC 3986 unreserved characters left literal.
func SortedQuery(params map[string]any) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		if key != "s" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+quote(JSValue(params[key])))
	}
	return strings.Join(parts, "&")
}

func quote(s string) string {
	const upper = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upper[c>>4])
		b.WriteByte(upper[c&0x0f])
	}
	return b.String()
}

func pythonString(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	default:
		return fmt.Sprint(v)
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
