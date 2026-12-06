package termutil

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// FormatFields renders structured log fields deterministically (sorted by key)
// as space-separated key=value pairs with full ANSI/control-sequence sanitization.
func FormatFields(fields map[string]any) string {
	if len(fields) == 0 {
		return ""
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		sk := strings.TrimSpace(Sanitize(k))
		if sk == "" {
			continue
		}
		if strings.ContainsAny(sk, " =\"") {
			sk = strconv.Quote(sk)
		}
		parts = append(parts, sk+"="+formatFieldValue(fields[k]))
	}
	return strings.Join(parts, " ")
}

func formatFieldValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		sv := Sanitize(x)
		if sv == "" || strings.ContainsAny(sv, " =\"") {
			return strconv.Quote(sv)
		}
		return sv
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	case uint16:
		return strconv.FormatUint(uint64(x), 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return Sanitize(fmt.Sprint(f))
		}
		return strconv.FormatFloat(f, 'f', -1, 32)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Sanitize(fmt.Sprint(x))
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return Sanitize(x.String())
	default:
		if raw, err := json.Marshal(x); err == nil {
			return Sanitize(string(raw))
		}
		sv := Sanitize(fmt.Sprint(x))
		if sv == "" || strings.ContainsAny(sv, " =\"") {
			return strconv.Quote(sv)
		}
		return sv
	}
}

// FormatBytes formats a byte count into a compact human-readable size string.
func FormatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n < kb:
		return fmt.Sprintf("%d B", n)
	case n < mb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	case n < gb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(gb))
	}
}
