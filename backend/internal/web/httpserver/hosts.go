package httpserver

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/SlashNephy/kotatsu/internal/lib/logattr"
)

// HostFilter は、受け付ける Host を決める (設計書 9.5、#546)。
// DNS リバインディングでは、Host が攻撃者のホスト名になるので、許したホスト名の一覧で拒む。
type HostFilter struct {
	// allowed は、受け付けるホスト名 (小文字)。
	allowed []string
	// acceptAny なら、どの Host も受け付ける。
	acceptAny bool
	logger    *slog.Logger
}

// NewHostFilter は、server.allowed_hosts の値 allowedHosts から HostFilter を作る。
// allowedHosts が空なら、どの Host も受け付ける。ただし strict なら、空でも IP アドレスと localhost だけを受け付ける。
func NewHostFilter(allowedHosts []string, strict bool, logger *slog.Logger) *HostFilter {
	allowed := make([]string, 0, len(allowedHosts))
	for _, host := range allowedHosts {
		allowed = append(allowed, strings.ToLower(strings.TrimSuffix(host, ".")))
	}

	return &HostFilter{allowed: allowed, acceptAny: len(allowed) == 0 && !strict, logger: logger}
}

// Allows は、ポートを含むこともあるホスト hostport を受け付けるかを返す。
// IP アドレスと localhost は、外部のサイトのホスト名から向け直されたものではないので、いつも受け付ける。
// ヘルスチェックのように、IP アドレスで直接つなぐ要求も通すためでもある。
func (f *HostFilter) Allows(hostport string) bool {
	if f.acceptAny {
		return true
	}
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if _, err := netip.ParseAddr(host); err == nil || host == "localhost" {
		return true
	}

	return slices.Contains(f.allowed, host)
}

// Middleware は、Host を受け付けないリクエストを 403 で拒否するミドルウェアを返す。X-Forwarded-Host は読まない。
func (f *HostFilter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !f.Allows(r.Host) {
			f.reject(w, r, r.Host)

			return
		}
		next.ServeHTTP(w, r)
	})
}

// reject は、受け付けないホスト host へのリクエストに、設定方法を案内する 403 を返す。
func (f *HostFilter) reject(w http.ResponseWriter, r *http.Request, host string) {
	f.logger.WarnContext(r.Context(), "rejected a request for a disallowed host", logattr.String("host", host))
	http.Error(w, fmt.Sprintf(
		"the host %s is not allowed. To allow it, add it to server.allowed_hosts (KOTATSU_SERVER_ALLOWED_HOSTS).",
		host), http.StatusForbidden)
}
