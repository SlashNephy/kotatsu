package httpserver_test

import (
	"cmp"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/clientinfo"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

const (
	trustedProxy = "10.0.0.2"
	// publicAddr は、プライベートでないアドレス (文書用の TEST-NET-3)。
	publicAddr = "203.0.113.5"
	lanAddr    = "192.168.1.5"
	hostName   = "kotatsu.local:8080"

	headerXFF   = "X-Forwarded-For"
	headerXRI   = "X-Real-IP"
	headerXFH   = "X-Forwarded-Host"
	headerXFP   = "X-Forwarded-Proto"
	schemeHTTPS = "https"
	schemeWSS   = "wss"
	// proxiedHost は、リバースプロキシが受けたホスト名。
	proxiedHost = "tv.example.com"
	// publicRejected は、インターネットの送信元を拒否したときの応答。
	publicRejected = "access from 203.0.113.5 is not allowed"
	headerOrigin   = "Origin"
	// allowedHost は、server.allowed_hosts に載せるホスト名。reboundHost は、DNS リバインディングで攻撃者が使うホスト名。
	allowedHost = "kotatsu.local"
	// listenAddr は、server.listen。
	listenAddr  = ":8080"
	reboundHost = "attacker.example"
	// ipv6Host は、IPv6 のループバックのアドレスを、URL のホストの形 (角括弧付き) で書いたもの。
	ipv6Host = "[::1]"
)

// clientEcho は、判定した送信元を応答のヘッダーに書く。
func clientEcho() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := clientinfo.From(r.Context())
		w.Header().Set("X-Client-IP", client.IP.String())
		w.Header().Set("X-Client-Origin", client.Origin())
	})
}

func TestAccessPolicy(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		wantStatus int
		wantIP     string
		wantOrigin string
		// wantBody は、拒否したときの応答に含まれるべき案内。
		wantBody string
		// clientIPHeader は、server.client_ip_header。空なら既定値を使う。
		clientIPHeader string
	}{
		{name: "private address", remoteAddr: lanAddr, wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "http://" + hostName},
		{name: "loopback", remoteAddr: "127.0.0.1", wantStatus: http.StatusOK, wantIP: "127.0.0.1", wantOrigin: "http://" + hostName},
		// Tailscale と CGNAT の共有アドレス空間は、既定では受け付けない (#1758)。
		{
			name: "tailscale is rejected by default", remoteAddr: tailscaleAddr, wantStatus: http.StatusForbidden,
			wantBody: "access from 100.101.102.103 is not allowed. To allow it, add the network to server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS) if it is in your home, or to server.allowed_external_networks (KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS) if it is not.",
		},
		{name: "IPv6 unique local", remoteAddr: "[fd00::1]", wantStatus: http.StatusOK, wantIP: "fd00::1", wantOrigin: "http://" + hostName},
		{
			name: "public address is rejected", remoteAddr: publicAddr, wantStatus: http.StatusForbidden,
			wantBody: "access from 203.0.113.5 is not allowed. To allow it, add the network to server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS) if it is in your home, or to server.allowed_external_networks (KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS) if it is not.",
		},
		{
			name: "forwarded header from an untrusted address is rejected with guidance", remoteAddr: lanAddr,
			headers:    map[string]string{headerXFF: publicAddr},
			wantStatus: http.StatusBadRequest,
			wantBody:   "X-Forwarded-For was sent from 192.168.1.5, which is not a trusted proxy. If this address is your reverse proxy, add it to server.trusted_proxies (KOTATSU_SERVER_TRUSTED_PROXIES).",
		},
		{
			name: "Forwarded header from an untrusted address is rejected too", remoteAddr: lanAddr,
			headers: map[string]string{"Forwarded": "for=203.0.113.5"}, wantStatus: http.StatusBadRequest, wantBody: "Forwarded was sent from 192.168.1.5",
		},
		{
			name: "client behind a trusted proxy", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeHTTPS, headerXFH: proxiedHost},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "https://" + proxiedHost,
		},
		{
			// WebSocket の接続を始める要求に、https ではなく wss を付けるリバースプロキシがある。
			name: "wss from a trusted proxy is https", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeWSS, headerXFH: proxiedHost},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "https://" + proxiedHost,
		},
		{
			name: "ws from a trusted proxy is http", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: "ws", headerXFH: proxiedHost},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "http://" + proxiedHost,
		},
		{
			name: "public client behind a trusted proxy is rejected", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: publicAddr},
			wantStatus: http.StatusForbidden, wantBody: publicRejected,
		},
		{
			// 左側は送信元が自由に書けるので、信頼済みのプロキシが足した右側から送信元を決める。
			name: "spoofed private address on the left is ignored", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: "10.0.0.9, " + publicAddr},
			wantStatus: http.StatusForbidden, wantBody: publicRejected,
		},
		{
			name: "chain of trusted proxies", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr + ", " + trustedProxy},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "http://" + hostName,
		},
		{
			name: "X-Real-IP behind a trusted proxy", remoteAddr: trustedProxy,
			headers:    map[string]string{"X-Real-IP": publicAddr},
			wantStatus: http.StatusForbidden, wantBody: publicRejected,
		},
		{
			// プロキシ自身のプライベートアドレスで判定すると、制限をすり抜けてしまう。
			name: "trusted proxy without forwarded client address is rejected", remoteAddr: trustedProxy,
			wantStatus: http.StatusBadRequest, wantBody: "the request from the trusted proxy 10.0.0.2 has neither X-Forwarded-For nor X-Real-IP",
		},
		{
			name: "X-Forwarded-For wins over X-Real-IP by default", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXRI: publicAddr},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "http://" + hostName,
		},
		{
			name: "X-Real-IP mode ignores X-Forwarded-For written by the client", remoteAddr: trustedProxy,
			clientIPHeader: headerXRI, headers: map[string]string{headerXFF: lanAddr, headerXRI: publicAddr},
			wantStatus: http.StatusForbidden, wantBody: publicRejected,
		},
		{
			name: "X-Real-IP mode", remoteAddr: trustedProxy,
			clientIPHeader: headerXRI, headers: map[string]string{headerXFF: publicAddr, headerXRI: lanAddr},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "http://" + hostName,
		},
		{
			name: "X-Real-IP mode applies the forwarded origin", remoteAddr: trustedProxy,
			clientIPHeader: headerXRI, headers: map[string]string{headerXRI: lanAddr, headerXFP: schemeHTTPS, headerXFH: proxiedHost},
			wantStatus: http.StatusOK, wantIP: lanAddr, wantOrigin: "https://" + proxiedHost,
		},
		{
			name: "X-Real-IP mode without X-Real-IP is rejected", remoteAddr: trustedProxy,
			clientIPHeader: headerXRI, headers: map[string]string{headerXFF: lanAddr},
			wantStatus: http.StatusBadRequest, wantBody: "the request from the trusted proxy 10.0.0.2 has no X-Real-IP",
		},
		{
			name: "invalid X-Real-IP", remoteAddr: trustedProxy,
			clientIPHeader: headerXRI, headers: map[string]string{headerXRI: "unknown"},
			wantStatus: http.StatusBadRequest, wantBody: `invalid X-Real-IP: "unknown" is not an IP address`,
		},
		{
			name: "invalid X-Forwarded-For", remoteAddr: trustedProxy,
			headers: map[string]string{headerXFF: "unknown"}, wantStatus: http.StatusBadRequest, wantBody: `invalid X-Forwarded-For: "unknown" is not an IP address`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clientIPHeader := tt.clientIPHeader
			if clientIPHeader == "" {
				clientIPHeader = config.Default().Server.ClientIPHeader
			}
			policy, err := httpserver.NewAccessPolicy(&config.Server{
				Listen: listenAddr, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{trustedProxy},
				ClientIPHeader: clientIPHeader,
			}, slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			handler := policy.Middleware(clientEcho())

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+hostName+"/", nil)
			req.RemoteAddr = tt.remoteAddr + ":51234"
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
			if tt.wantStatus != http.StatusOK {
				assert.Contains(t, rec.Body.String(), tt.wantBody)

				return
			}
			assert.Equal(t, tt.wantIP, rec.Header().Get("X-Client-IP"))
			assert.Equal(t, tt.wantOrigin, rec.Header().Get("X-Client-Origin"))
		})
	}
}

// TestAccessPolicyExternalNetworks は、家の中の範囲に加えて、家の外の項目に書いた範囲からも受け付け、
// 家の中の範囲を空にすれば、家の外の範囲からだけ受け付けることを確認する (#1759)。
// tailscaleAddr は、Tailscale と CGNAT の共有アドレス空間のアドレス。
const tailscaleAddr = "100.101.102.103"

func TestAccessPolicyExternalNetworks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		private    []string
		remoteAddr string
		wantStatus int
	}{
		{name: "tailscale added to the defaults", private: config.DefaultPrivateNetworks(), remoteAddr: tailscaleAddr, wantStatus: http.StatusOK},
		{name: "home network with the defaults", private: config.DefaultPrivateNetworks(), remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "internet is still rejected", private: config.DefaultPrivateNetworks(), remoteAddr: publicAddr, wantStatus: http.StatusForbidden},
		{name: "only tailscale", private: []string{}, remoteAddr: tailscaleAddr, wantStatus: http.StatusOK},
		{name: "home network without the private networks", private: []string{}, remoteAddr: lanAddr, wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			policy, err := httpserver.NewAccessPolicy(&config.Server{
				Listen: listenAddr, AllowedPrivateNetworks: tt.private, AllowedExternalNetworks: []string{"100.64.0.0/10"}, TrustedProxies: []string{trustedProxy},
				ClientIPHeader: config.Default().Server.ClientIPHeader,
			}, slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+hostName+"/", nil)
			req.RemoteAddr = tt.remoteAddr + ":51234"
			rec := httptest.NewRecorder()
			policy.Middleware(clientEcho()).ServeHTTP(rec, req)
			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
		})
	}
}

// TestAccessPolicyAllowedHosts は、server.allowed_hosts を設定したとき、一覧にない Host のリクエストを拒むことを確認する (#546)。
// DNS リバインディングでは、Host が攻撃者のホスト名になる。
func TestAccessPolicyAllowedHosts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		allowedHosts []string
		host         string
		remoteAddr   string
		headers      map[string]string
		wantStatus   int
		wantOrigin   string
	}{
		{name: "no list allows any host", allowedHosts: []string{}, host: reboundHost, remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "listed host with a port", allowedHosts: []string{allowedHost}, host: hostName, remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "host names are compared case-insensitively", allowedHosts: []string{"Kotatsu.Local"}, host: "KOTATSU.local", remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "rebound host is rejected", allowedHosts: []string{allowedHost}, host: reboundHost + listenAddr, remoteAddr: lanAddr, wantStatus: http.StatusForbidden},
		{name: "IPv4 literal is always allowed", allowedHosts: []string{allowedHost}, host: "192.168.1.2" + listenAddr, remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "IPv6 literal is always allowed", allowedHosts: []string{allowedHost}, host: "[fd00::2]" + listenAddr, remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "localhost is always allowed", allowedHosts: []string{allowedHost}, host: "localhost" + listenAddr, remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{
			name: "forwarded host from a trusted proxy is checked", allowedHosts: []string{proxiedHost}, host: trustedProxy + listenAddr, remoteAddr: trustedProxy,
			headers: map[string]string{headerXFF: lanAddr, headerXFH: proxiedHost}, wantStatus: http.StatusOK,
		},
		{
			name: "rebound forwarded host is rejected", allowedHosts: []string{proxiedHost}, host: proxiedHost, remoteAddr: trustedProxy,
			headers: map[string]string{headerXFF: lanAddr, headerXFH: reboundHost}, wantStatus: http.StatusForbidden,
		},
		{
			// 値を追記するプロキシ (Apache の mod_proxy の既定) では、最左の値は送信元が書いた値になる (#1434)。
			name: "a sender-written allowed host before an appended rebound host is rejected", allowedHosts: []string{proxiedHost}, host: proxiedHost,
			remoteAddr: trustedProxy, headers: map[string]string{headerXFF: lanAddr, headerXFH: proxiedHost + ", " + reboundHost}, wantStatus: http.StatusForbidden,
		},
		{
			name: "allowed hosts appended by two proxies are accepted", allowedHosts: []string{proxiedHost, allowedHost}, host: proxiedHost,
			remoteAddr: trustedProxy, headers: map[string]string{headerXFF: lanAddr, headerXFH: proxiedHost + ", " + hostName}, wantStatus: http.StatusOK,
		},
		{
			// 最左の値が空でも、オリジンに使うホストは確認から外さない。外すと、Host の値がそのままオリジンになる。
			name: "an empty first forwarded host does not leave the rebound Host unchecked", allowedHosts: []string{proxiedHost}, host: reboundHost,
			remoteAddr: trustedProxy, headers: map[string]string{headerXFF: lanAddr, headerXFH: ", " + proxiedHost}, wantStatus: http.StatusOK,
			wantOrigin: "http://" + proxiedHost,
		},
		{
			name: "only empty forwarded hosts fall back to checking the Host", allowedHosts: []string{proxiedHost}, host: reboundHost,
			remoteAddr: trustedProxy, headers: map[string]string{headerXFF: lanAddr, headerXFH: ", "}, wantStatus: http.StatusForbidden,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			policy, err := httpserver.NewAccessPolicy(&config.Server{
				Listen: listenAddr, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{trustedProxy},
				ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: tt.allowedHosts,
			}, slog.New(slog.DiscardHandler))
			require.NoError(t, err)

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+tt.host+"/", nil)
			req.RemoteAddr = tt.remoteAddr + ":51234"
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			policy.Middleware(clientEcho()).ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
			if tt.wantStatus == http.StatusForbidden {
				assert.Contains(t, rec.Body.String(), "To allow it, add it to server.allowed_hosts (KOTATSU_SERVER_ALLOWED_HOSTS).")
			}
			if tt.wantOrigin != "" {
				assert.Equal(t, tt.wantOrigin, rec.Header().Get("X-Client-Origin"))
			}
		})
	}
}

func TestRequireSameOrigin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		method     string
		remoteAddr string
		// host は、リクエストの Host。空なら hostName。
		host       string
		headers    map[string]string
		wantStatus int
	}{
		{name: "GET does not need an Origin", method: http.MethodGet, remoteAddr: lanAddr, wantStatus: http.StatusOK},
		{name: "same origin", method: http.MethodPost, remoteAddr: lanAddr, headers: map[string]string{headerOrigin: "http://" + hostName}, wantStatus: http.StatusOK},
		{name: "different origin", method: http.MethodPost, remoteAddr: lanAddr, headers: map[string]string{headerOrigin: "http://evil.example.com"}, wantStatus: http.StatusForbidden},
		{name: "different port", method: http.MethodPost, remoteAddr: lanAddr, headers: map[string]string{headerOrigin: "http://kotatsu.local:9090"}, wantStatus: http.StatusForbidden},
		{name: "missing Origin", method: http.MethodPost, remoteAddr: lanAddr, wantStatus: http.StatusForbidden},
		{
			name: "same origin over HTTPS behind a trusted proxy", method: http.MethodPost, remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeHTTPS, headerXFH: proxiedHost, headerOrigin: "https://" + proxiedHost},
			wantStatus: http.StatusOK,
		},
		{
			name: "default port in the forwarded host", method: http.MethodPost, remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeHTTPS, headerXFH: proxiedHost + ":443", headerOrigin: "https://" + proxiedHost},
			wantStatus: http.StatusOK,
		},
		{
			name: "plain HTTP origin is not the HTTPS origin", method: http.MethodPost, remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeHTTPS, headerXFH: proxiedHost, headerOrigin: "http://" + proxiedHost},
			wantStatus: http.StatusForbidden,
		},
		// IPv6 のアドレスは、既定のポートを除いても角括弧を付けたまま比較する (#2326)。
		{name: "IPv6 host with the default port", method: http.MethodPost, remoteAddr: lanAddr, host: ipv6Host + ":80", headers: map[string]string{headerOrigin: "http://" + ipv6Host}, wantStatus: http.StatusOK},
		{name: "IPv6 origin with the default port", method: http.MethodPost, remoteAddr: lanAddr, host: ipv6Host, headers: map[string]string{headerOrigin: "http://" + ipv6Host + ":80"}, wantStatus: http.StatusOK},
		{name: "IPv6 host without a port", method: http.MethodPost, remoteAddr: lanAddr, host: ipv6Host, headers: map[string]string{headerOrigin: "http://" + ipv6Host}, wantStatus: http.StatusOK},
		{name: "IPv6 host with another port", method: http.MethodPost, remoteAddr: lanAddr, host: ipv6Host + ":8080", headers: map[string]string{headerOrigin: "http://" + ipv6Host}, wantStatus: http.StatusForbidden},
		{
			name: "IPv6 forwarded host with the default port", method: http.MethodPost, remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeHTTPS, headerXFH: ipv6Host + ":443", headerOrigin: "https://" + ipv6Host},
			wantStatus: http.StatusOK,
		},
	}
	policy, err := httpserver.NewAccessPolicy(&config.Server{
		Listen: listenAddr, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{trustedProxy},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	handler := policy.Middleware(httpserver.RequireSameOrigin(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(t.Context(), tt.method, "http://"+hostName+"/internal/auth/logout", nil)
			if tt.host != "" {
				req.Host = tt.host
			}
			req.RemoteAddr = tt.remoteAddr + ":51234"
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
		})
	}
}

// TestRequireSameOriginUpgrade は、WebSocket の接続を始める GET も、同じオリジンからだけ受け付けることを確認する。
func TestRequireSameOriginUpgrade(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		wantStatus int
	}{
		{name: "same origin", remoteAddr: lanAddr, headers: map[string]string{headerOrigin: "http://" + hostName}, wantStatus: http.StatusOK},
		{name: "different origin", remoteAddr: lanAddr, headers: map[string]string{headerOrigin: "http://evil.example.com"}, wantStatus: http.StatusForbidden},
		{name: "missing Origin", remoteAddr: lanAddr, wantStatus: http.StatusForbidden},
		{
			name: "same origin behind a trusted proxy", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeHTTPS, headerXFH: proxiedHost, headerOrigin: "https://" + proxiedHost},
			wantStatus: http.StatusOK,
		},
		{
			name: "same origin behind a proxy that sends wss", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeWSS, headerXFH: proxiedHost, headerOrigin: "https://" + proxiedHost},
			wantStatus: http.StatusOK,
		},
		{
			name: "http Origin behind a proxy that sends wss", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: schemeWSS, headerXFH: proxiedHost, headerOrigin: "http://" + proxiedHost},
			wantStatus: http.StatusForbidden,
		},
		{
			name: "https Origin behind a proxy that sends ws", remoteAddr: trustedProxy,
			headers:    map[string]string{headerXFF: lanAddr, headerXFP: "ws", headerXFH: proxiedHost, headerOrigin: "https://" + proxiedHost},
			wantStatus: http.StatusForbidden,
		},
	}
	policy, err := httpserver.NewAccessPolicy(&config.Server{
		Listen: listenAddr, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{trustedProxy},
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	handler := policy.Middleware(httpserver.RequireSameOriginUpgrade(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+hostName+"/internal/media/jikkyo/jk1/ws", nil)
			req.RemoteAddr = tt.remoteAddr + ":51234"
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
		})
	}
}

// TestAccessPolicyLinkLocal は、IPv6 のリンクローカルアドレスに付くゾーン ID (インターフェース名など) を除いて判定することを確認する。
// net/http は、リンクローカルアドレスの接続元を、ゾーン ID を付けて RemoteAddr に入れる。
func TestAccessPolicyLinkLocal(t *testing.T) {
	t.Parallel()

	const (
		linkLocal = "fe80::1"
		zoned     = "[" + linkLocal + "%eth0]"
	)
	tests := []struct {
		name       string
		remoteAddr string
		trusted    []string
		headers    map[string]string
		// clientIPHeader は、server.client_ip_header。空なら既定値を使う。
		clientIPHeader string
		wantStatus     int
		wantIP         string
	}{
		{name: "client", remoteAddr: zoned, wantStatus: http.StatusOK, wantIP: linkLocal},
		{
			name: "trusted proxy", remoteAddr: zoned, trusted: []string{"fe80::/10"},
			headers: map[string]string{headerXFF: lanAddr}, wantStatus: http.StatusOK, wantIP: lanAddr,
		},
		{
			name: "public client behind a trusted proxy is still rejected", remoteAddr: zoned, trusted: []string{"fe80::/10"},
			headers: map[string]string{headerXFF: publicAddr}, wantStatus: http.StatusForbidden,
		},
		{
			name: "client in X-Forwarded-For", remoteAddr: trustedProxy, trusted: []string{trustedProxy},
			headers: map[string]string{headerXFF: linkLocal + "%eth0"}, wantStatus: http.StatusOK, wantIP: linkLocal,
		},
		{
			name: "client with a port in X-Forwarded-For", remoteAddr: trustedProxy, trusted: []string{trustedProxy},
			headers: map[string]string{headerXFF: zoned + ":51234"}, wantStatus: http.StatusOK, wantIP: linkLocal,
		},
		{
			name: "client in X-Real-IP", remoteAddr: trustedProxy, trusted: []string{trustedProxy}, clientIPHeader: config.ClientIPHeaderXRealIP,
			headers: map[string]string{headerXRI: linkLocal + "%eth0"}, wantStatus: http.StatusOK, wantIP: linkLocal,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			policy, err := httpserver.NewAccessPolicy(&config.Server{
				Listen: listenAddr, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: tt.trusted,
				ClientIPHeader: cmp.Or(tt.clientIPHeader, config.Default().Server.ClientIPHeader),
			}, slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+hostName+"/", nil)
			req.RemoteAddr = tt.remoteAddr + ":51234"
			for name, value := range tt.headers {
				req.Header.Set(name, value)
			}
			rec := httptest.NewRecorder()
			policy.Middleware(clientEcho()).ServeHTTP(rec, req)
			assert.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())
			assert.Equal(t, tt.wantIP, rec.Header().Get("X-Client-IP"))
		})
	}
}
