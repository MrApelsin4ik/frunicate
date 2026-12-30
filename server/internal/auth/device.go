package auth

import "strings"

// DeviceKind is a best-effort display hint, derived from the current session.
func DeviceKind(userAgent string) string {
	ua := strings.ToLower(userAgent)
	switch {
	case strings.Contains(ua, "ipad"), strings.Contains(ua, "tablet"), strings.Contains(ua, "android") && !strings.Contains(ua, "mobile"):
		return "tablet"
	case strings.Contains(ua, "android"), strings.Contains(ua, "iphone"), strings.Contains(ua, "ipod"), strings.Contains(ua, "mobile"):
		return "smartphone"
	case strings.Contains(ua, "windows"), strings.Contains(ua, "mac os"), strings.Contains(ua, "linux"):
		return "laptop"
	default:
		return ""
	}
}
