package config_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/config"
)

const (
	yamlURL = "postgres://yaml@db/kotatsu"
	envURL  = "postgres://env@db/kotatsu"
	fileURL = "postgres://file@db/kotatsu"

	envKeyURL   = "KOTATSU_DATABASE_URL"
	envKeyPools = "KOTATSU_STORAGE_POOLS"
	// envKeyDataDir と envKeyTimeshiftDir は、データディレクトリとタイムシフト用のディレクトリを渡す環境変数。
	envKeyDataDir      = "KOTATSU_STORAGE_DATA_DIR"
	envKeyTimeshiftDir = "KOTATSU_STORAGE_TIMESHIFT_DIR"
	// poolMain は、プールの設定を確認するテストで使うプール ID。
	poolMain = "main"
	// envKeyTunerURL は、チューナーサーバーの URL を渡す環境変数。
	envKeyTunerURL = "KOTATSU_TUNER_URL"
	// edcbHost は、テストで使う EDCB のホスト名。
	edcbHost = "edcb.local"
	// envKeyTunerKind は、チューナーサーバーの種類の環境変数 (#1530)。
	envKeyTunerKind = "KOTATSU_TUNER_KIND"
	// envKeyEDCBAddress は、EDCB の接続先の環境変数 (#1530)。
	envKeyEDCBAddress = "KOTATSU_TUNER_EDCB_ADDRESS"
	// tunerURL は、テストで使う Mirakurun 互換のチューナーサーバーの URL。
	tunerURL = "http://mirakurun:40772/"
	// envKeyArmURL は、作品 ID の対応を取り込む URL を渡す環境変数。
	envKeyArmURL = "KOTATSU_ANIME_LINKING_ARM_URL"
	// errTimeshiftOverlapsDataDir と errTimeshiftOverlapsMain は、タイムシフトのディレクトリが、データディレクトリかプール main と重なるときのエラー。
	errTimeshiftOverlapsDataDir = "storage.timeshift_dir (KOTATSU_STORAGE_TIMESHIFT_DIR): must not be the same as, inside, or a parent of storage.data_dir"
	errTimeshiftOverlapsMain    = `storage.timeshift_dir (KOTATSU_STORAGE_TIMESHIFT_DIR): must not be the same as, inside, or a parent of the mount point of pool "main"`
	// leakedWord は、エラーに漏れてはいけない、URL に含めた資格情報の一部。
	leakedWord = "hunter2"

	// Default の既定値。127.0.0.1:9090 は設計書の付録 A で定めている。
	defaultServerListen  = ":8080"
	defaultMetricsListen = "127.0.0.1:9090"
	// 設計書の付録 A の初期値。
	defaultOTLPMetricsIntervalSeconds = 60

	testIssuer    = "https://idp.example.com"
	envOIDCIssuer = "KOTATSU_AUTH_OIDC_ISSUER"
	defaultGroups = "groups"
	testClientID  = "kotatsu"
	envOIDCClient = "KOTATSU_AUTH_OIDC_CLIENT_ID"
	envTrue       = "true"

	// 画面に移した項目 (#1869) を設定する画面と、その環境変数。
	retentionScreen    = "/admin/retention"
	integrationsScreen = "/admin/integrations"
	recordingScreen    = "/admin/recording"
	envHIBPEnabled     = "KOTATSU_AUTH_HIBP_ENABLED"
	keyHIBPEnabled     = "auth.hibp.enabled"
	// envOTLPInterval は、OTLP でメトリクスを送る間隔の環境変数。
	envOTLPInterval = "KOTATSU_TELEMETRY_OTLP_METRICS_INTERVAL_SECONDS"
)

// defaultOIDC は、OIDC の既定値 (OIDC でのログインは無効)。
func defaultOIDC() config.OIDC {
	return config.OIDC{
		Issuer: "", ClientID: "", ClientSecret: "", RedirectURL: "",
		Scopes: []string{"openid", "profile", "email"}, DisplayName: "OIDC", UsernameClaim: "preferred_username",
		AutoCreate: config.AutoCreate{
			Enabled: false, GroupsClaim: defaultGroups, AdminGroups: []string{}, MemberGroups: []string{}, ViewerGroups: []string{},
		},
	}
}

// varLibKotatsu は、テストのデータディレクトリ。
const varLibKotatsu = "/var/lib/kotatsu"

// noPools は、プールを設定していないときの Storage。
func noPools() config.Storage {
	return config.Storage{Pools: map[string]string{}, PoolOrder: []string{}, Libraries: map[string]string{}}
}

// mntMain は、プール main のマウント先。
const mntMain = "/mnt/main"

// zzAndAA は、マージキーと別名の確認で使う 2 つのプール。書いた順 (zz、aa) が ID の昇順と逆になるように選んでいる。
func zzAndAA() map[string]string {
	return map[string]string{"zz": "/mnt/zz", "aa": "/mnt/aa"}
}

func TestLoadPrecedence(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		file    string
		wantURL string
		wantErr string
	}{
		{
			name:    "yaml only",
			yaml:    "database:\n  url: " + yamlURL + "\n",
			wantURL: yamlURL,
		},
		{
			name:    "env overrides yaml",
			yaml:    "database:\n  url: " + yamlURL + "\n",
			env:     map[string]string{envKeyURL: envURL},
			wantURL: envURL,
		},
		{
			name:    "file overrides yaml",
			yaml:    "database:\n  url: " + yamlURL + "\n",
			file:    fileURL + "\n",
			wantURL: fileURL,
		},
		{
			name:    "env and file conflict",
			yaml:    "database:\n  url: " + yamlURL + "\n",
			env:     map[string]string{envKeyURL: envURL},
			file:    fileURL,
			wantErr: "both KOTATSU_DATABASE_URL and KOTATSU_DATABASE_URL_FILE are set",
		},
		{
			name:    "env without yaml",
			env:     map[string]string{envKeyURL: envURL},
			wantURL: envURL,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			env := maps.Clone(tt.env)
			if env == nil {
				env = map[string]string{}
			}
			if tt.file != "" {
				env["KOTATSU_DATABASE_URL_FILE"] = writeFile(t, dir, "database_url", tt.file)
			}
			path := ""
			if tt.yaml != "" {
				path = writeFile(t, dir, "config.yaml", tt.yaml)
			}

			cfg, err := config.Load(path, lookup(env))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantURL, cfg.Database.URL.Value())
		})
	}
}

// defaultTuner は、URL のほかは既定のままのチューナーサーバーの設定。
func defaultTuner(url config.Secret) config.Tuner {
	return config.Tuner{
		Kind: config.TunerKindMirakurun, URL: url,
		EDCB: config.EDCB{Address: "", NetworkTVIDStart: config.DefaultEDCBNetworkTVIDStart, NetworkTVIDCount: config.DefaultEDCBNetworkTVIDCount, BonDrivers: []string{}},
	}
}

func TestLoadAppliesDefaultsAndOverrides(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		yaml string
		env  map[string]string
		want *config.Config
	}{
		{
			name: "defaults",
			env:  map[string]string{envKeyURL: envURL},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
			},
		},
		{
			name: "otlp endpoint",
			env: map[string]string{
				envKeyURL:                         envURL,
				"KOTATSU_TELEMETRY_OTLP_ENDPOINT": "http://collector:4318",
			},
			want: &config.Config{
				TimeZone:  config.DefaultTimeZone,
				Server:    config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:   config.Metrics{Listen: defaultMetricsListen},
				Database:  config.Database{URL: envURL, Pooler: false},
				Telemetry: config.Telemetry{OTLPEndpoint: "http://collector:4318"},
				Storage:   noPools(),
				Tuner:     defaultTuner(""),
			},
		},
		{
			name: "yaml and env for different fields",
			yaml: "server:\n  listen: 127.0.0.1:3000\ndatabase:\n  pooler: true\n",
			env: map[string]string{
				envKeyURL:                envURL,
				"KOTATSU_METRICS_LISTEN": ":9100",
				"KOTATSU_METRICS_PPROF":  "true",
			},
			want: &config.Config{
				Server:   config.Server{Listen: "127.0.0.1:3000", AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: ":9100", Pprof: true},
				Database: config.Database{URL: envURL, Pooler: true},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
			},
		},
		{
			name: "postgresql scheme",
			env:  map[string]string{envKeyURL: "postgresql://db/kotatsu"},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: "postgresql://db/kotatsu", Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
			},
		},
		{
			// 照会するかどうかは画面で決める (#1869) ので、環境変数で渡しても読まずに、無視したことを挙げる。
			name: "have i been pwned",
			yaml: "auth:\n  hibp:\n    url: https://hibp.example.com\n",
			env:  map[string]string{envKeyURL: envURL, envHIBPEnabled: envTrue},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
				Auth:     config.Auth{HIBP: config.HIBP{URL: "https://hibp.example.com"}},
				Ignored:  []config.IgnoredSetting{{Key: keyHIBPEnabled, Env: envHIBPEnabled, Screen: integrationsScreen}},
			},
		},
		{
			name: "oidc",
			yaml: "auth:\n  oidc:\n    issuer: https://idp.example.com\n    client_id: kotatsu\n    auto_create:\n      enabled: true\n",
			env: map[string]string{
				envKeyURL: envURL, "KOTATSU_AUTH_OIDC_SCOPES": "openid, groups",
				"KOTATSU_AUTH_OIDC_AUTO_CREATE_ADMIN_GROUPS": "admins", "KOTATSU_AUTH_OIDC_AUTO_CREATE_VIEWER_GROUPS": "family,guests",
			},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
				Auth: config.Auth{OIDC: config.OIDC{
					Issuer: testIssuer, ClientID: testClientID, ClientSecret: "", RedirectURL: "",
					Scopes: []string{"openid", "groups"}, DisplayName: "OIDC", UsernameClaim: "preferred_username",
					AutoCreate: config.AutoCreate{
						Enabled: true, GroupsClaim: defaultGroups, AdminGroups: []string{"admins"}, MemberGroups: []string{}, ViewerGroups: []string{"family", "guests"},
					},
				}},
			},
		},
		{
			// 監査ログの保持期間は画面で決める (#1869) ので、設定ファイルに書いてあっても、起動を止めずに無視したことを挙げる。
			name: "audit retention in yaml",
			yaml: "audit:\n  retention_days: 30\n  client_info_retention_days: 7\n",
			env:  map[string]string{envKeyURL: envURL},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
				Ignored: []config.IgnoredSetting{
					{Key: "audit.retention_days", Env: "", Screen: retentionScreen},
					{Key: "audit.client_info_retention_days", Env: "", Screen: retentionScreen},
				},
			},
		},
		{
			name: "networks from yaml and env",
			yaml: "server:\n  allowed_external_networks: [0.0.0.0/0]\n",
			env: map[string]string{
				envKeyURL:                                    envURL,
				"KOTATSU_SERVER_TRUSTED_PROXIES":             " 10.0.0.1, 10.0.1.0/24 ,",
				"KOTATSU_SERVER_CLIENT_IP_HEADER":            "X-Real-IP",
				"KOTATSU_SERVER_ALLOWED_HOSTS":               "tv.example.com, kotatsu.local",
				"KOTATSU_SERVER_DENIED_DESTINATION_NETWORKS": "2001:db8:1::/56",
			},
			want: &config.Config{
				Server: config.Server{
					Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{"0.0.0.0/0"}, TrustedProxies: []string{"10.0.0.1", "10.0.1.0/24"},
					ClientIPHeader: config.ClientIPHeaderXRealIP, AllowedHosts: []string{"tv.example.com", "kotatsu.local"}, DeniedDestinationNetworks: []string{"2001:db8:1::/56"},
				},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
			},
		},
		{
			// 家の中で受け付ける範囲を狭める (#1759)。
			name: "narrower private networks",
			yaml: "server:\n  allowed_private_networks: [192.168.1.0/24, 10.1.2.3, \"fd00::/8\"]\n",
			env:  map[string]string{envKeyURL: envURL},
			want: &config.Config{
				Server: config.Server{
					Listen: defaultServerListen, AllowedPrivateNetworks: []string{"192.168.1.0/24", "10.1.2.3", "fd00::/8"}, AllowedExternalNetworks: []string{},
					TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{},
				},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
			},
		},
		{
			name: "tuner server url from env",
			yaml: "",
			env: map[string]string{
				envKeyURL:      envURL,
				envKeyTunerURL: tunerURL,
			},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(tunerURL),
			},
		},
		{
			name: "env overrides yaml boolean",
			yaml: "database:\n  pooler: true\n",
			env: map[string]string{
				envKeyURL:                 envURL,
				"KOTATSU_DATABASE_POOLER": "false",
			},
			want: &config.Config{
				Server:   config.Server{Listen: defaultServerListen, AllowedPrivateNetworks: config.DefaultPrivateNetworks(), AllowedExternalNetworks: []string{}, TrustedProxies: []string{}, ClientIPHeader: config.ClientIPHeaderXForwardedFor, AllowedHosts: []string{}, DeniedDestinationNetworks: []string{}},
				Metrics:  config.Metrics{Listen: defaultMetricsListen},
				Database: config.Database{URL: envURL, Pooler: false},
				Storage:  noPools(),
				Tuner:    defaultTuner(""),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}

			cfg, err := config.Load(path, lookup(tt.env))
			require.NoError(t, err)
			// OIDC を扱わないケースでは、既定値のままであることを確認する。
			if tt.want.Auth.OIDC.Scopes == nil {
				tt.want.Auth.OIDC = defaultOIDC()
			}
			// kyusu の設定は TestLoadKyusu で確認するので、ここでは既定値のままであることだけを確認する。
			tt.want.Kyusu = config.Kyusu{Encoder: config.EncoderX264, VAAPIDevice: defaultVAAPIDevice, WorkDir: ""}
			// 画面に移した項目を書いていないケースでは、無視した項目はない。
			if tt.want.Ignored == nil {
				tt.want.Ignored = []config.IgnoredSetting{}
			}
			// OTLP のメトリクスの設定は TestLoadTelemetry で確認するので、ここでは既定値のままであることだけを確認する。
			tt.want.Telemetry.OTLPMetricsProtocol = config.OTLPProtocolGRPC
			tt.want.Telemetry.OTLPMetricsIntervalSeconds = defaultOTLPMetricsIntervalSeconds
			tt.want.Telemetry.OTLPMetricsExclude = []string{}
			// タイムゾーンは、このテーブルでは変えないので、既定値になる。読み込みは TestLoadTimeZone で確認する。
			want := *tt.want
			want.TimeZone = config.DefaultTimeZone
			assert.Equal(t, &want, cfg)
		})
	}
}

// TestLoadStorage は、保存先プールとデータディレクトリを、YAML と環境変数から読むことを確認する。
func TestLoadStorage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		yaml string
		env  map[string]string
		want config.Storage
	}{
		{
			name: "storage pools in yaml",
			// 書いた順を、ID の昇順ではなく、そのまま PoolOrder に残す。
			yaml: "storage:\n  pools:\n    sub-2: /mnt/sub\n    main: /mnt/main\n  data_dir: /var/lib/kotatsu\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: map[string]string{poolMain: mntMain, "sub-2": "/mnt/sub"}, PoolOrder: []string{"sub-2", poolMain}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			// マージキーで入れたプールも、ID の昇順ではなく、書いた順に並べる (#2310)。
			name: "storage pools merged with a merge key",
			yaml: "storage:\n  pools:\n    <<: {zz: /mnt/zz, aa: /mnt/aa}\n  data_dir: /var/lib/kotatsu\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: zzAndAA(), PoolOrder: []string{"zz", "aa"}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			// マージキーで入れたプールは << の位置に並べる。同じ ID は、直に書いたほうの値と位置を使う。
			// 並びで渡した対応は前のものを優先する。
			name: "merged storage pools at the position of the merge key",
			yaml: "storage:\n  pools:\n    first: /mnt/first\n    <<: [{zz: /mnt/zz, main: /mnt/other}, {aa: /mnt/aa, zz: /mnt/zz2}]\n" +
				"    main: /mnt/main\n  data_dir: /var/lib/kotatsu\n",
			env: map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools:     map[string]string{"first": "/mnt/first", "zz": "/mnt/zz", "aa": "/mnt/aa", poolMain: mntMain},
				PoolOrder: []string{"first", "zz", "aa", poolMain}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			// マージした対応の中のマージキーも解決する。
			name: "storage pools merged with a nested merge key",
			yaml: "storage:\n  pools:\n    <<: {<<: {zz: /mnt/zz}, aa: /mnt/aa}\n  data_dir: /var/lib/kotatsu\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: zzAndAA(), PoolOrder: []string{"zz", "aa"}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			// 別名で書いたプールも別名の指す対応に書いた順に並べる。
			name: "storage pools given by an alias",
			yaml: "storage:\n  <<: {pools: &pools {zz: /mnt/zz, aa: /mnt/aa}}\n  pools: *pools\n  data_dir: /var/lib/kotatsu\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: zzAndAA(), PoolOrder: []string{"zz", "aa"}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			// マージキーに別名の並びを渡しても、別名の指す対応を並びの順に読む。
			name: "storage pools merged from aliases",
			yaml: "storage:\n  <<: [{pools: &zz {zz: /mnt/zz}}, {pools: &aa {aa: /mnt/aa}}]\n  pools:\n    <<: [*zz, *aa]\n" +
				"  data_dir: /var/lib/kotatsu\n",
			env: map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: zzAndAA(), PoolOrder: []string{"zz", "aa"}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			// 別名で書いたプール ID はアンカーの名前ではなく、別名の指す ID で並べる。
			name: "storage pool id given by an alias",
			yaml: "storage:\n  <<: {pools: {&first zz: /mnt/other}}\n  pools:\n    *first : /mnt/zz\n    aa: /mnt/aa\n" +
				"  data_dir: /var/lib/kotatsu\n",
			env: map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: zzAndAA(), PoolOrder: []string{"zz", "aa"}, DataDir: varLibKotatsu, Libraries: map[string]string{},
			},
		},
		{
			name: "env replaces storage pools in yaml",
			yaml: "storage:\n  pools:\n    main: /mnt/main\n",
			env: map[string]string{
				envKeyURL:     envURL,
				envKeyPools:   "main=/data/main, archive=/data/archive",
				envKeyDataDir: "/data/kotatsu",
			},
			// 環境変数は設定ファイルの対応を丸ごと置き換えるので、順も環境変数に書いた順になる。
			want: config.Storage{
				Pools: map[string]string{poolMain: "/data/main", "archive": "/data/archive"}, PoolOrder: []string{poolMain, "archive"}, DataDir: "/data/kotatsu", Libraries: map[string]string{},
			},
		},
		{
			name: "env sets the timeshift directory",
			env: map[string]string{
				envKeyURL:          envURL,
				envKeyDataDir:      "/srv/kotatsu",
				envKeyTimeshiftDir: "/data/timeshift",
			},
			want: config.Storage{
				Pools: map[string]string{}, PoolOrder: []string{}, DataDir: "/srv/kotatsu", TimeshiftDir: "/data/timeshift", Libraries: map[string]string{},
			},
		},
		{
			// 名前の先頭が同じでも、別のディレクトリなら重ならない。
			name: "timeshift directory next to the pool and the data directory",
			yaml: "storage:\n  pools:\n    main: /mnt/main\n  data_dir: /mnt/main-data\n  timeshift_dir: /mnt/main2\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: map[string]string{poolMain: mntMain}, PoolOrder: []string{poolMain}, DataDir: "/mnt/main-data", TimeshiftDir: "/mnt/main2", Libraries: map[string]string{},
			},
		},
		{
			name: "libraries in yaml",
			yaml: "storage:\n  pools:\n    main: /mnt/pool\n  data_dir: /var/lib/kotatsu\n  libraries:\n    anime: /mnt/anime\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Storage{
				Pools: map[string]string{poolMain: "/mnt/pool"}, PoolOrder: []string{poolMain}, DataDir: varLibKotatsu,
				Libraries: map[string]string{"anime": "/mnt/anime"},
			},
		},
		{
			name: "env replaces libraries in yaml",
			yaml: "storage:\n  data_dir: /var/lib/kotatsu\n  libraries:\n    anime: /mnt/anime\n",
			env:  map[string]string{envKeyURL: envURL, "KOTATSU_STORAGE_LIBRARIES": "backup=/mnt/backup, old=/mnt/old"},
			want: config.Storage{
				Pools: map[string]string{}, PoolOrder: []string{}, DataDir: varLibKotatsu,
				Libraries: map[string]string{"backup": "/mnt/backup", "old": "/mnt/old"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg, err := config.Load(writeFile(t, t.TempDir(), "config.yaml", nativePaths(tt.yaml)), lookup(nativeEnv(tt.env)))
			require.NoError(t, err)
			want := tt.want
			want.Pools = nativeEnv(want.Pools)
			want.Libraries = nativeEnv(want.Libraries)
			want.DataDir, want.TimeshiftDir = nativePaths(want.DataDir), nativePaths(want.TimeshiftDir)
			assert.Equal(t, want, cfg.Storage)
		})
	}
}

// defaultVAAPIDevice は、VAAPI で使うデバイスの既定値。
const defaultVAAPIDevice = "/dev/dri/renderD128"

// TestLoadKyusu は、kyusu の設定を、YAML と環境変数から読み、知らないエンコーダーを拒むことを確認する。
func TestLoadKyusu(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		want    config.Kyusu
		wantErr string
	}{
		{
			name: "default encoder", env: map[string]string{envKeyURL: envURL},
			want: config.Kyusu{Encoder: config.EncoderX264, VAAPIDevice: defaultVAAPIDevice, WorkDir: ""},
		},
		{
			name: "yaml", yaml: "kyusu:\n  encoder: vaapi\n  vaapi_device: /dev/dri/renderD129\n  work_dir: /var/kyusu\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Kyusu{Encoder: config.EncoderVAAPI, VAAPIDevice: "/dev/dri/renderD129", WorkDir: "/var/kyusu"},
		},
		{
			name: "env", env: map[string]string{envKeyURL: envURL, "KOTATSU_KYUSU_ENCODER": "nvenc", "KOTATSU_KYUSU_WORK_DIR": "/tmp/kyusu"},
			want: config.Kyusu{Encoder: config.EncoderNVENC, VAAPIDevice: defaultVAAPIDevice, WorkDir: "/tmp/kyusu"},
		},
		{
			name: "unknown encoder", env: map[string]string{envKeyURL: envURL, "KOTATSU_KYUSU_ENCODER": "amf"},
			wantErr: "kyusu.encoder (KOTATSU_KYUSU_ENCODER): must be one of x264, vaapi, qsv, nvenc",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}
			cfg, err := config.Load(path, lookup(tt.env))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.Kyusu)
		})
	}
}

func TestLoadTimeZone(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		want    string
		wantErr string
	}{
		{name: "default time zone", env: map[string]string{envKeyURL: envURL}, want: "Asia/Tokyo"},
		{name: "time zone in yaml", yaml: "time_zone: Europe/London\n", env: map[string]string{envKeyURL: envURL}, want: "Europe/London"},
		{name: "time zone in env", env: map[string]string{envKeyURL: envURL, "KOTATSU_TIME_ZONE": "America/New_York"}, want: "America/New_York"},
		{
			name: "unknown", env: map[string]string{envKeyURL: envURL, "KOTATSU_TIME_ZONE": "Asia/Edo"},
			wantErr: "time_zone (KOTATSU_TIME_ZONE): must be an IANA time zone name such as Asia/Tokyo",
		},
		{
			// time.LoadLocation は空を UTC とみなすが、書き忘れと見分けられないので誤りにする。
			name: "empty", yaml: "time_zone: \"\"\n", env: map[string]string{envKeyURL: envURL},
			wantErr: "time_zone (KOTATSU_TIME_ZONE): must be an IANA time zone name such as Asia/Tokyo",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}
			cfg, err := config.Load(path, lookup(tt.env))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			location, err := cfg.Location()
			require.NoError(t, err)
			assert.Equal(t, tt.want, location.String())
		})
	}
}

// TestLoadTuner は、チューナーサーバーの種類と、EDCB の接続先と NetworkTV の ID の範囲を読み、誤りを起動時に通知することを確認する (#1530)。
func TestLoadTuner(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		yaml     string
		env      map[string]string
		want     config.Tuner
		wantUses bool
		wantErrs []string
	}{
		{
			name: "既定は Mirakurun 互換",
			env:  map[string]string{envKeyURL: envURL, envKeyTunerURL: tunerURL},
			want: config.Tuner{
				Kind: config.TunerKindMirakurun, URL: tunerURL,
				EDCB: config.EDCB{Address: "", NetworkTVIDStart: 1000, NetworkTVIDCount: 32, BonDrivers: []string{}},
			},
			wantUses: true,
		},
		{
			name: "YAML で EDCB を選ぶ",
			yaml: "tuner:\n  kind: edcb\n  edcb:\n    address: 192.168.1.10\n    network_tv_id_start: 2000\n    network_tv_id_count: 8\n    bon_drivers: [BonDriver_mirakc.dll]\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Tuner{
				Kind: config.TunerKindEDCB, URL: "",
				EDCB: config.EDCB{Address: "192.168.1.10", NetworkTVIDStart: 2000, NetworkTVIDCount: 8, BonDrivers: []string{"BonDriver_mirakc.dll"}},
			},
			wantUses: true,
		},
		{
			name: "環境変数で EDCB を選ぶ",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: "[::1]:14510",
				"KOTATSU_TUNER_EDCB_BON_DRIVERS": "BonDriver_A.dll, BonDriver_B.dll",
			},
			want: config.Tuner{
				Kind: config.TunerKindEDCB, URL: "",
				EDCB: config.EDCB{Address: "[::1]:14510", NetworkTVIDStart: 1000, NetworkTVIDCount: 32, BonDrivers: []string{"BonDriver_A.dll", "BonDriver_B.dll"}},
			},
			wantUses: true,
		},
		{
			name:     "知らない種類",
			env:      map[string]string{envKeyURL: envURL, envKeyTunerKind: "mahiron"},
			wantErrs: []string{"tuner.kind (KOTATSU_TUNER_KIND): must be mirakurun or edcb"},
		},
		{
			name:     "EDCB の接続先がない",
			env:      map[string]string{envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB},
			wantErrs: []string{"tuner.edcb.address (KOTATSU_TUNER_EDCB_ADDRESS): is required when tuner.kind is edcb"},
		},
		{
			name: "EDCB を選んで URL も書いた",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: edcbHost, envKeyTunerURL: tunerURL,
			},
			wantErrs: []string{"tuner.url (KOTATSU_TUNER_URL): must be empty when tuner.kind is edcb; set tuner.edcb.address instead"},
		},
		{
			name: "EDCB の接続先の形が違う",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: edcbHost + ":99999",
			},
			wantErrs: []string{"tuner.edcb.address (KOTATSU_TUNER_EDCB_ADDRESS): must have a port between 1 and 65535"},
		},
		{
			name: "EDCB の接続先にコロンが多い",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: edcbHost + "::4510",
			},
			wantErrs: []string{"tuner.edcb.address (KOTATSU_TUNER_EDCB_ADDRESS): must be a host or host:port such as 192.168.1.10:4510"},
		},
		{
			name: "EDCB のポートが数でない",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: edcbHost + ":abc",
			},
			wantErrs: []string{"tuner.edcb.address (KOTATSU_TUNER_EDCB_ADDRESS): must have a port between 1 and 65535"},
		},
		{
			name: "EDCB の接続先にポートのない IPv6",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: "::1",
			},
			want: config.Tuner{
				Kind: config.TunerKindEDCB, URL: "",
				EDCB: config.EDCB{Address: "::1", NetworkTVIDStart: 1000, NetworkTVIDCount: 32, BonDrivers: []string{}},
			},
			wantUses: true,
		},
		{
			name: "URL のない Mirakurun 互換",
			env:  map[string]string{envKeyURL: envURL},
			want: defaultTuner(""),
			// URL がなければ、チューナーサーバーはないものとして扱う。
			wantUses: false,
		},
		{
			name: "NetworkTV の ID の範囲が違う",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: edcbHost,
				"KOTATSU_TUNER_EDCB_NETWORK_TV_ID_START": "0", "KOTATSU_TUNER_EDCB_NETWORK_TV_ID_COUNT": "0",
			},
			wantErrs: []string{
				"tuner.edcb.network_tv_id_start (KOTATSU_TUNER_EDCB_NETWORK_TV_ID_START): must be between 1 and 2147483647",
				"tuner.edcb.network_tv_id_count (KOTATSU_TUNER_EDCB_NETWORK_TV_ID_COUNT): must be between 1 and 1000",
			},
		},
		{
			name: "NetworkTV の ID が上限を越える",
			env: map[string]string{
				envKeyURL: envURL, envKeyTunerKind: config.TunerKindEDCB, envKeyEDCBAddress: edcbHost,
				"KOTATSU_TUNER_EDCB_NETWORK_TV_ID_START": "2147483640", "KOTATSU_TUNER_EDCB_NETWORK_TV_ID_COUNT": "32",
			},
			wantErrs: []string{"tuner.edcb.network_tv_id_count (KOTATSU_TUNER_EDCB_NETWORK_TV_ID_COUNT): the IDs must not exceed 2147483647"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}
			cfg, err := config.Load(path, lookup(tt.env))
			if len(tt.wantErrs) > 0 {
				require.Error(t, err)
				for _, want := range tt.wantErrs {
					assert.Contains(t, err.Error(), want)
				}

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.Tuner)
			assert.Equal(t, tt.wantUses, cfg.Tuner.UsesTunerServer())
		})
	}
}

// TestLoadAnimeLinking は、作品 ID の対応を取り込む URL を、YAML、環境変数、ファイルから読み、誤りを起動時に通知することを確認する (設計書 3.8)。
func TestLoadAnimeLinking(t *testing.T) {
	t.Parallel()

	const armURL = "https://example.com/private/arm.json?token=abc"
	dir := t.TempDir()
	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		want    string
		wantErr string
	}{
		{name: "既定では、空にして kawaiioverflow/arm を使う", env: map[string]string{envKeyURL: envURL}, want: ""},
		{name: "YAML から読む", yaml: "anime_linking:\n  arm_url: " + armURL + "\n", env: map[string]string{envKeyURL: envURL}, want: armURL},
		{name: "環境変数から読む", env: map[string]string{envKeyURL: envURL, envKeyArmURL: armURL}, want: armURL},
		{
			name: "ファイルから読む",
			env:  map[string]string{envKeyURL: envURL, envKeyArmURL + "_FILE": writeFile(t, dir, "arm_url", armURL+"\n")},
			want: armURL,
		},
		{
			name:    "http でも https でもない URL は拒む",
			env:     map[string]string{envKeyURL: envURL, envKeyArmURL: "example.com/arm.json"},
			wantErr: "anime_linking.arm_url (KOTATSU_ANIME_LINKING_ARM_URL): must be an http:// or https:// URL",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}
			cfg, err := config.Load(path, lookup(tt.env))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.AnimeLinking.ArmURL.Value())
		})
	}
}

// TestLoadTelemetry は、OTLP でメトリクスを送る設定を、YAML、環境変数、ファイルから読み、誤りを起動時に通知することを確認する (#962)。
func TestLoadTelemetry(t *testing.T) {
	t.Parallel()

	headersFile := writeFile(t, t.TempDir(), "headers", "Mackerel-Api-Key=xxx\n")
	tests := []struct {
		name        string
		yaml        string
		env         map[string]string
		want        config.Telemetry
		wantHeaders map[string]string
		wantErr     string
	}{
		{
			name: "metrics defaults", env: map[string]string{envKeyURL: envURL},
			want: config.Telemetry{
				OTLPEndpoint: "", OTLPMetricsEndpoint: "", OTLPMetricsProtocol: config.OTLPProtocolGRPC, OTLPMetricsHeaders: "",
				OTLPMetricsIntervalSeconds: defaultOTLPMetricsIntervalSeconds, OTLPMetricsExclude: []string{},
			},
			wantHeaders: map[string]string{},
		},
		{
			name: "metrics env",
			env: map[string]string{
				envKeyURL: envURL,
				"KOTATSU_TELEMETRY_OTLP_METRICS_ENDPOINT": "https://otlp.mackerelio.com:4317",
				"KOTATSU_TELEMETRY_OTLP_METRICS_PROTOCOL": "http/protobuf",
				envOTLPInterval:                               "30",
				"KOTATSU_TELEMETRY_OTLP_METRICS_EXCLUDE":      "go_*,process_*",
				"KOTATSU_TELEMETRY_OTLP_METRICS_HEADERS_FILE": headersFile,
			},
			want: config.Telemetry{
				OTLPEndpoint: "", OTLPMetricsEndpoint: "https://otlp.mackerelio.com:4317", OTLPMetricsProtocol: config.OTLPProtocolHTTP,
				OTLPMetricsHeaders: "Mackerel-Api-Key=xxx", OTLPMetricsIntervalSeconds: 30, OTLPMetricsExclude: []string{"go_*", "process_*"},
			},
			wantHeaders: map[string]string{"Mackerel-Api-Key": "xxx"},
		},
		{
			name: "metrics yaml",
			yaml: "telemetry:\n  otlp_metrics_endpoint: http://collector:4317\n  otlp_metrics_exclude: [go_gc_duration_seconds]\n",
			env:  map[string]string{envKeyURL: envURL},
			want: config.Telemetry{
				OTLPEndpoint: "", OTLPMetricsEndpoint: "http://collector:4317", OTLPMetricsProtocol: config.OTLPProtocolGRPC, OTLPMetricsHeaders: "",
				OTLPMetricsIntervalSeconds: defaultOTLPMetricsIntervalSeconds, OTLPMetricsExclude: []string{"go_gc_duration_seconds"},
			},
			wantHeaders: map[string]string{},
		},
		{
			name: "invalid endpoint", env: map[string]string{envKeyURL: envURL, "KOTATSU_TELEMETRY_OTLP_METRICS_ENDPOINT": "ftp://x"},
			wantErr: "telemetry.otlp_metrics_endpoint (KOTATSU_TELEMETRY_OTLP_METRICS_ENDPOINT): must be an http:// or https:// URL",
		},
		{
			name: "invalid protocol", env: map[string]string{envKeyURL: envURL, "KOTATSU_TELEMETRY_OTLP_METRICS_PROTOCOL": "udp"},
			wantErr: "telemetry.otlp_metrics_protocol (KOTATSU_TELEMETRY_OTLP_METRICS_PROTOCOL): must be grpc or http/protobuf",
		},
		{
			name: "invalid headers", env: map[string]string{envKeyURL: envURL, "KOTATSU_TELEMETRY_OTLP_METRICS_HEADERS": "novalue"},
			wantErr: "telemetry.otlp_metrics_headers (KOTATSU_TELEMETRY_OTLP_METRICS_HEADERS):",
		},
		{
			name: "invalid interval", env: map[string]string{envKeyURL: envURL, envOTLPInterval: "0"},
			wantErr: "telemetry.otlp_metrics_interval_seconds (KOTATSU_TELEMETRY_OTLP_METRICS_INTERVAL_SECONDS): must be positive",
		},
		{
			name: "invalid exclude pattern", env: map[string]string{envKeyURL: envURL, "KOTATSU_TELEMETRY_OTLP_METRICS_EXCLUDE": "["},
			wantErr: `telemetry.otlp_metrics_exclude (KOTATSU_TELEMETRY_OTLP_METRICS_EXCLUDE): "[" is not a valid pattern`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}
			cfg, err := config.Load(path, lookup(tt.env))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.Telemetry)
			headers, err := cfg.Telemetry.OTLPMetricsHeaderMap()
			require.NoError(t, err)
			assert.Equal(t, tt.wantHeaders, headers)
		})
	}
}

func TestLoadRejectsInvalidConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		yaml     string
		env      map[string]string
		wantErrs []string
	}{
		{
			name:     "missing required field",
			wantErrs: []string{"database.url (KOTATSU_DATABASE_URL): is required"},
		},
		{
			name: "invalid boolean",
			env: map[string]string{
				envKeyURL:                 envURL,
				"KOTATSU_DATABASE_POOLER": "maybe",
			},
			wantErrs: []string{"database.pooler (KOTATSU_DATABASE_POOLER): must be a boolean"},
		},
		{
			name: "invalid listen addresses",
			env: map[string]string{
				envKeyURL:                envURL,
				"KOTATSU_SERVER_LISTEN":  "8080",
				"KOTATSU_METRICS_LISTEN": "localhost",
			},
			wantErrs: []string{
				"server.listen (KOTATSU_SERVER_LISTEN): must be in the form host:port",
				"metrics.listen (KOTATSU_METRICS_LISTEN): must be in the form host:port",
			},
		},
		{
			name: "invalid networks",
			env: map[string]string{
				envKeyURL:          envURL,
				envPrivateNetworks: "10.0.0.0/8,example.com",
			},
			wantErrs: []string{`server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS): "example.com" must be a CIDR or an IP address`},
		},
		{
			name: "invalid client ip header",
			env: map[string]string{
				envKeyURL:                         envURL,
				"KOTATSU_SERVER_CLIENT_IP_HEADER": "Forwarded",
			},
			wantErrs: []string{`server.client_ip_header (KOTATSU_SERVER_CLIENT_IP_HEADER): must be X-Forwarded-For or X-Real-IP`},
		},
		{
			name: "allowed host with a port",
			env: map[string]string{
				envKeyURL:                      envURL,
				"KOTATSU_SERVER_ALLOWED_HOSTS": "tv.example.com:443",
			},
			wantErrs: []string{`server.allowed_hosts (KOTATSU_SERVER_ALLOWED_HOSTS): "tv.example.com:443" must be a host name without a scheme, port, or path`},
		},
		{
			name: "invalid tuner server url",
			env: map[string]string{
				envKeyURL:      envURL,
				envKeyTunerURL: "mirakurun:40772",
			},
			wantErrs: []string{"tuner.url (KOTATSU_TUNER_URL): must be an http:// or https:// URL"},
		},
		{
			name: "short secret key",
			env: map[string]string{
				envKeyURL:                 envURL,
				"KOTATSU_AUTH_SECRET_KEY": "too-short",
			},
			wantErrs: []string{"auth.secret_key (KOTATSU_AUTH_SECRET_KEY): must be at least 32 bytes"},
		},
		{
			name: "invalid have i been pwned url",
			env: map[string]string{
				envKeyURL:               envURL,
				"KOTATSU_AUTH_HIBP_URL": "api.pwnedpasswords.com",
			},
			wantErrs: []string{"auth.hibp.url (KOTATSU_AUTH_HIBP_URL): must be an http:// or https:// URL"},
		},
		{
			name: "oidc without client id and openid scope",
			env: map[string]string{
				envKeyURL: envURL, envOIDCIssuer: testIssuer, "KOTATSU_AUTH_OIDC_SCOPES": "profile",
			},
			wantErrs: []string{
				"auth.oidc.client_id (KOTATSU_AUTH_OIDC_CLIENT_ID): is required when auth.oidc.issuer is set",
				"auth.oidc.scopes (KOTATSU_AUTH_OIDC_SCOPES): must include openid",
			},
		},
		{
			name: "oidc auto_create without groups",
			env: map[string]string{
				envKeyURL: envURL, envOIDCIssuer: testIssuer, envOIDCClient: testClientID,
				"KOTATSU_AUTH_OIDC_AUTO_CREATE_ENABLED": envTrue,
			},
			wantErrs: []string{"auth.oidc.auto_create (KOTATSU_AUTH_OIDC_AUTO_CREATE): needs at least one of admin_groups, member_groups or viewer_groups"},
		},
		{
			name: "oidc auto_create without username claim",
			yaml: "auth:\n  oidc:\n    username_claim: \"\"\n",
			env: map[string]string{
				envKeyURL: envURL, envOIDCIssuer: testIssuer, envOIDCClient: testClientID,
				"KOTATSU_AUTH_OIDC_AUTO_CREATE_ENABLED": envTrue, "KOTATSU_AUTH_OIDC_AUTO_CREATE_MEMBER_GROUPS": "family",
			},
			wantErrs: []string{"auth.oidc.username_claim (KOTATSU_AUTH_OIDC_USERNAME_CLAIM): is required when auto_create is enabled"},
		},
		{
			name: "invalid oidc issuer",
			env: map[string]string{
				envKeyURL: envURL, envOIDCIssuer: "idp.example.com", envOIDCClient: testClientID,
			},
			wantErrs: []string{"auth.oidc.issuer (KOTATSU_AUTH_OIDC_ISSUER): must be an http:// or https:// URL"},
		},
		{
			name: "non-integer otlp metrics interval",
			env: map[string]string{
				envKeyURL:       envURL,
				envOTLPInterval: "a minute",
			},
			wantErrs: []string{"telemetry.otlp_metrics_interval_seconds (KOTATSU_TELEMETRY_OTLP_METRICS_INTERVAL_SECONDS): must be an integer"},
		},
		{
			name: "invalid otlp endpoint",
			env: map[string]string{
				envKeyURL:                         envURL,
				"KOTATSU_TELEMETRY_OTLP_ENDPOINT": "collector:4318",
			},
			wantErrs: []string{"telemetry.otlp_endpoint (KOTATSU_TELEMETRY_OTLP_ENDPOINT): must be an http:// or https:// URL"},
		},
		{
			name: "invalid pool ID and relative mount point",
			yaml: "storage:\n  pools:\n    Main: /mnt/main\n    sub: mnt/sub\n  data_dir: /var/lib/kotatsu\n",
			env:  map[string]string{envKeyURL: envURL},
			wantErrs: []string{
				`storage.pools (KOTATSU_STORAGE_POOLS): pool ID "Main" must consist of`,
				`storage.pools (KOTATSU_STORAGE_POOLS): mount point of pool "sub" must be an absolute path`,
			},
		},
		{
			name:     "pools without the data directory",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{"storage.data_dir (KOTATSU_STORAGE_DATA_DIR): is required when storage.pools is set"},
		},
		{
			name:     "relative data directory",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n  data_dir: var/lib/kotatsu\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{"storage.data_dir (KOTATSU_STORAGE_DATA_DIR): must be an absolute path"},
		},
		{
			name:     "relative timeshift directory",
			yaml:     "storage:\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: var/timeshift\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{"storage.timeshift_dir (KOTATSU_STORAGE_TIMESHIFT_DIR): must be an absolute path"},
		},
		{
			name:     "timeshift directory without the data directory",
			yaml:     "storage:\n  timeshift_dir: /var/timeshift\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{"storage.timeshift_dir (KOTATSU_STORAGE_TIMESHIFT_DIR): requires storage.data_dir"},
		},
		{
			name:     "timeshift directory same as the data directory",
			yaml:     "storage:\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /var/lib/kotatsu/\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsDataDir},
		},
		{
			name:     "timeshift directory inside the data directory",
			yaml:     "storage:\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /var/lib/kotatsu/timeshift\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsDataDir},
		},
		{
			name:     "timeshift directory containing the data directory",
			yaml:     "storage:\n  data_dir: /var/lib/kotatsu/data\n  timeshift_dir: /var/lib/kotatsu/../kotatsu\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsDataDir},
		},
		{
			name:     "timeshift directory same as a pool",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /mnt/main\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsMain},
		},
		{
			name:     "timeshift directory inside a pool",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /mnt/main/timeshift\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsMain},
		},
		{
			name:     "root timeshift directory containing everything",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n    sub: /srv/sub\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsDataDir},
		},
		{
			name:     "timeshift directory containing a pool but not the data directory",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n    sub: /mnt/sub\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /mnt\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{errTimeshiftOverlapsMain},
		},
		{
			name:     "relative backup directory",
			yaml:     "backup:\n  dir: backups\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{"backup.dir (KOTATSU_BACKUP_DIR): must be an absolute path"},
		},
		{
			name:     "backup directory inside the data directory",
			yaml:     "storage:\n  data_dir: /var/lib/kotatsu\nbackup:\n  dir: /var/lib/kotatsu/backups\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{"backup.dir (KOTATSU_BACKUP_DIR): must not be the same as, inside, or a parent of storage.data_dir"},
		},
		{
			name:     "backup directory containing a pool",
			yaml:     "storage:\n  pools:\n    main: /mnt/main\n  data_dir: /var/lib/kotatsu\nbackup:\n  dir: /mnt\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{`backup.dir (KOTATSU_BACKUP_DIR): must not be the same as, inside, or a parent of the mount point of pool "main"`},
		},
		{
			name: "malformed pools in env",
			env: map[string]string{
				envKeyURL:   envURL,
				envKeyPools: "main:/mnt/main",
			},
			wantErrs: []string{"storage.pools (KOTATSU_STORAGE_POOLS): must be a comma-separated list of key=value"},
		},
		{
			name: "duplicated pool in env",
			env: map[string]string{
				envKeyURL:   envURL,
				envKeyPools: "main=/a,main=/b",
			},
			wantErrs: []string{`storage.pools (KOTATSU_STORAGE_POOLS): key "main" is given more than once`},
		},
		{
			name:     "unknown key in yaml",
			yaml:     "database:\n  uri: " + yamlURL + "\n",
			wantErrs: []string{"field uri not found"},
		},
		{
			name:     "missing secret file",
			env:      map[string]string{"KOTATSU_DATABASE_URL_FILE": "/nonexistent/database_url"},
			wantErrs: []string{"database.url (KOTATSU_DATABASE_URL): failed to read the file given by KOTATSU_DATABASE_URL_FILE"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", nativePaths(tt.yaml))
			}

			_, err := config.Load(path, lookup(nativeEnv(tt.env)))
			require.Error(t, err)
			for _, want := range tt.wantErrs {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

// TestLoadRejectsInvalidLibraries は、ライブラリ (#1734) の名前とディレクトリの誤りを、まとめて返すことを確認する。
func TestLoadRejectsInvalidLibraries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		yaml     string
		env      map[string]string
		wantErrs []string
	}{
		{
			name: "invalid libraries",
			yaml: "storage:\n  pools:\n    main: /mnt/main\n  data_dir: /var/lib/kotatsu\n  timeshift_dir: /mnt/timeshift\n" +
				"  libraries:\n    main: /mnt/other\n    Anime: /mnt/anime\n    rel: mnt/rel\n    data: /var/lib/kotatsu/sub\n    ts: /mnt\n",
			env: map[string]string{envKeyURL: envURL},
			wantErrs: []string{
				`storage.libraries (KOTATSU_STORAGE_LIBRARIES): library name "Anime" must consist of`,
				`storage.libraries (KOTATSU_STORAGE_LIBRARIES): library name "main" is already used by a storage pool`,
				`storage.libraries (KOTATSU_STORAGE_LIBRARIES): directory of library "rel" must be an absolute path`,
				`storage.libraries (KOTATSU_STORAGE_LIBRARIES): directory of library "data" must not be the same as, inside, or a parent of storage.data_dir`,
				`storage.libraries (KOTATSU_STORAGE_LIBRARIES): directory of library "ts" must not be the same as, inside, or a parent of storage.timeshift_dir`,
			},
		},
		{
			name:     "libraries without the data directory",
			yaml:     "storage:\n  libraries:\n    anime: /mnt/anime\n",
			env:      map[string]string{envKeyURL: envURL},
			wantErrs: []string{`storage.libraries (KOTATSU_STORAGE_LIBRARIES): library "anime" requires storage.data_dir to keep the seek index`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := config.Load(writeFile(t, t.TempDir(), "config.yaml", nativePaths(tt.yaml)), lookup(nativeEnv(tt.env)))
			require.Error(t, err)
			for _, want := range tt.wantErrs {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

func TestLoadErrorDoesNotLeakSecret(t *testing.T) {
	t.Parallel()

	secretURL := (&url.URL{Scheme: "mysql", User: url.UserPassword("user", "hunter2"), Host: "db", Path: "/kotatsu"}).String()

	_, err := config.Load("", lookup(map[string]string{envKeyURL: secretURL}))
	require.ErrorContains(t, err, "database.url (KOTATSU_DATABASE_URL): must use the postgres:// or postgresql:// scheme")
	assert.NotContains(t, err.Error(), "hunter2")
}

// TestSecretURLErrorDoesNotLeakSecret は、秘密情報として扱う URL が不正なときに、エラーに URL を含めないことを確認する。
func TestSecretURLErrorDoesNotLeakSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		envKey string
		want   string
	}{
		{envKey: envKeyTunerURL, want: "tuner.url (KOTATSU_TUNER_URL): must be a valid URL"},
		{envKey: envKeyArmURL, want: "anime_linking.arm_url (KOTATSU_ANIME_LINKING_ARM_URL): must be a valid URL"},
	}
	for _, tt := range tests {
		t.Run(tt.envKey, func(t *testing.T) {
			t.Parallel()

			// パスワードに "%zz" のような不正なエスケープがあると、url.Parse は URL の全文を含むエラーを返す。
			secretURL := "http://user:" + leakedWord + "%zz@example.com:40772/"

			_, err := config.Load("", lookup(map[string]string{envKeyURL: envURL, tt.envKey: secretURL}))
			require.ErrorContains(t, err, tt.want)
			assert.NotContains(t, err.Error(), leakedWord)
		})
	}
}

func TestSecretIsRedactedInOutput(t *testing.T) {
	t.Parallel()

	value := (&url.URL{Scheme: "postgres", User: url.UserPassword("user", "hunter2"), Host: "db", Path: "/kotatsu"}).String()
	cfg := config.Default()
	cfg.Database.URL = config.Secret(value)

	var logBuf bytes.Buffer
	slog.New(slog.NewJSONHandler(&logBuf, nil)).Info("config", slog.Any("config", cfg))
	jsonBytes, err := json.Marshal(cfg.Database.URL)
	require.NoError(t, err)

	tests := []struct {
		name string
		out  string
	}{
		{name: "slog", out: logBuf.String()},
		{name: "json", out: string(jsonBytes)},
		{name: "%v", out: fmt.Sprintf("%v", cfg)},
		{name: "%+v", out: fmt.Sprintf("%+v", cfg)},
		{name: "%#v", out: fmt.Sprintf("%#v", cfg)},
		{name: "%q", out: fmt.Sprintf("%q", cfg.Database.URL)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.NotContains(t, tt.out, "hunter2")
			assert.Contains(t, tt.out, "[REDACTED]")
		})
	}

	assert.Equal(t, value, cfg.Database.URL.Value())
}

func lookup(env map[string]string) config.LookupEnv {
	return func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

// TestLoadIgnoresMovedSettings は、画面で設定するようになった項目 (#1869) を、設定ファイルや環境変数に書いてあっても、
// 起動を止めずに読まず、無視した項目として挙げることを確認する。同じセクションの、設定に残した項目は読む。
func TestLoadIgnoresMovedSettings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		yaml        string
		env         map[string]string
		wantIgnored []config.IgnoredSetting
		wantErr     string
		// wantWhisperCommand と wantHIBPURL は、移した項目と同じセクションに残した項目の値。
		wantWhisperCommand string
		wantHIBPURL        string
	}{
		{
			name: "every moved setting in the environment, even with values that used to be rejected",
			env: map[string]string{
				envKeyURL: envURL, "KOTATSU_AUDIT_RETENTION_DAYS": "a year", "KOTATSU_AUDIT_CLIENT_INFO_RETENTION_DAYS": "0",
				envHIBPEnabled: envTrue, "KOTATSU_WEB_PUSH_SUBJECT": "admin@kotatsu.example",
				"KOTATSU_THUMBNAIL_DISABLE_PREVIEW": envTrue, "KOTATSU_POWER_MANAGE_SLEEP": "false", "KOTATSU_CAPTIONS_THREADS": "-1",
			},
			wantIgnored: []config.IgnoredSetting{
				{Key: "audit.retention_days", Env: "KOTATSU_AUDIT_RETENTION_DAYS", Screen: retentionScreen},
				{Key: "audit.client_info_retention_days", Env: "KOTATSU_AUDIT_CLIENT_INFO_RETENTION_DAYS", Screen: retentionScreen},
				{Key: keyHIBPEnabled, Env: envHIBPEnabled, Screen: integrationsScreen},
				{Key: "web_push.subject", Env: "KOTATSU_WEB_PUSH_SUBJECT", Screen: integrationsScreen},
				{Key: "thumbnail.disable_preview", Env: "KOTATSU_THUMBNAIL_DISABLE_PREVIEW", Screen: recordingScreen},
				{Key: "power.manage_sleep", Env: "KOTATSU_POWER_MANAGE_SLEEP", Screen: recordingScreen},
				{Key: "captions.threads", Env: "KOTATSU_CAPTIONS_THREADS", Screen: recordingScreen},
			},
		},
		{
			name: "whole sections in the config file",
			yaml: "web_push:\n  subject: mailto:admin@kotatsu.example\nthumbnail:\n  disable_preview: true\npower:\n  manage_sleep: false\n",
			env:  map[string]string{envKeyURL: envURL},
			wantIgnored: []config.IgnoredSetting{
				{Key: "web_push.subject", Env: "", Screen: integrationsScreen},
				{Key: "thumbnail.disable_preview", Env: "", Screen: recordingScreen},
				{Key: "power.manage_sleep", Env: "", Screen: recordingScreen},
			},
		},
		{
			name: "next to settings that stay in the config file",
			yaml: "captions:\n  threads: 4\n  whisper_command: /opt/whisper/whisper-cli\nauth:\n  hibp:\n    enabled: true\n    url: https://hibp.example.com\n",
			env:  map[string]string{envKeyURL: envURL},
			wantIgnored: []config.IgnoredSetting{
				{Key: keyHIBPEnabled, Env: "", Screen: integrationsScreen},
				{Key: "captions.threads", Env: "", Screen: recordingScreen},
			},
			wantWhisperCommand: "/opt/whisper/whisper-cli", wantHIBPURL: "https://hibp.example.com",
		},
		{
			// 実況のチャンネルの対応は、対応 (map) の形のまま無視する。
			name: "jikkyo channels in the config file and the environment",
			yaml: "jikkyo:\n  channels:\n    \"4:101\": jk101\n",
			env:  map[string]string{envKeyURL: envURL, "KOTATSU_JIKKYO_CHANNELS": "4:101=jk101, 32736:1024=jk1"},
			wantIgnored: []config.IgnoredSetting{
				{Key: "jikkyo.channels", Env: "", Screen: "/admin/services"},
				{Key: "jikkyo.channels", Env: "KOTATSU_JIKKYO_CHANNELS", Screen: "/admin/services"},
			},
		},
		{
			// 値を書かずにセクションだけを残していても、起動を止めない。
			name:        "an empty section in the config file",
			yaml:        "audit:\n",
			env:         map[string]string{envKeyURL: envURL},
			wantIgnored: []config.IgnoredSetting{},
		},
		{
			// 綴りを間違えたキーは、移した項目と同じセクションにあっても、今までどおり拒む。
			name:    "a misspelled key in a moved section",
			yaml:    "audit:\n  retention_dayz: 30\n",
			env:     map[string]string{envKeyURL: envURL},
			wantErr: "audit",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", tt.yaml)
			}
			cfg, err := config.Load(path, lookup(tt.env))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantIgnored, cfg.Ignored)
			assert.Equal(t, tt.wantWhisperCommand, cfg.Captions.WhisperCommand)
			assert.Equal(t, tt.wantHIBPURL, cfg.Auth.HIBP.URL)
		})
	}
}

// TestLoadRejectsTimeshiftDirectoryReachedByAnotherPath は、タイムシフト用のディレクトリが、名前の上では重ならなくても、
// ファイルシステムが同じディレクトリとみなすものの中にあれば、拒否することを確認する (#1097)。
// 大文字と小文字を区別しない NTFS や APFS では、大文字と小文字だけが違うパスが同じディレクトリになる。その代わりに、シンボリックリンクを置く。
func TestLoadRejectsTimeshiftDirectoryReachedByAnotherPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	pool := filepath.Join(root, "main")
	require.NoError(t, os.Mkdir(pool, 0o755))
	require.NoError(t, os.Symlink(pool, filepath.Join(root, "alias")))

	tests := []struct {
		name         string
		timeshiftDir string
		wantErr      bool
	}{
		{name: "プールの中を別のパスで指す", timeshiftDir: filepath.Join(root, "alias", "timeshift"), wantErr: true},
		{name: "プールそのものを別のパスで指す", timeshiftDir: filepath.Join(root, "alias"), wantErr: true},
		{name: "重ならない", timeshiftDir: filepath.Join(root, "timeshift"), wantErr: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := config.Load("", lookup(map[string]string{
				envKeyURL:          envURL,
				envKeyPools:        "main=" + pool,
				envKeyDataDir:      filepath.Join(root, "data"),
				envKeyTimeshiftDir: tt.timeshiftDir,
			}))
			if tt.wantErr {
				require.ErrorContains(t, err, errTimeshiftOverlapsMain)

				return
			}
			require.NoError(t, err)
		})
	}
}

// rootedPath は、テストの値の中の、/ から始まる絶対パス。
var rootedPath = regexp.MustCompile(`(^|[\s=,])/`)

// nativePaths は、テストの値の中の、/ から始まる絶対パスを、この OS の絶対パスにする。
// Windows では、/mnt/main はドライブ文字がないので絶対パスにならない。C: を前に付ける。ほかの OS では、そのまま返す。
func nativePaths(s string) string {
	if runtime.GOOS != "windows" {
		return s
	}

	return rootedPath.ReplaceAllString(s, "${1}C:/")
}

// nativeEnv は、値の中の絶対パスを nativePaths で変換したコピーを返す。
func nativeEnv(env map[string]string) map[string]string {
	if env == nil {
		return nil
	}
	native := make(map[string]string, len(env))
	for k, v := range env {
		native[k] = nativePaths(v)
	}

	return native
}

const (
	// envPrivateNetworks と envExternalNetworks は、接続を受け付ける、家の中と外の送信元のネットワークの環境変数。
	envPrivateNetworks  = "KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS"
	envExternalNetworks = "KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS"
	// tailscale は、Tailscale と CGNAT の共有アドレス空間 (RFC 6598)。
	tailscale = "100.64.0.0/10"
	// internet は、IPv4 のインターネット全体。
	internet = "0.0.0.0/0"
)

// TestLoadAddsExternalNetworks は、既定の家の中の範囲を書き直さずに、家の外の範囲を足せることを確認する (#1759)。
func TestLoadAddsExternalNetworks(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load("", lookup(map[string]string{envKeyURL: envURL, envExternalNetworks: tailscale + ",203.0.113.0/24"}))
	require.NoError(t, err)
	assert.Equal(t, config.DefaultPrivateNetworks(), cfg.Server.AllowedPrivateNetworks)
	assert.Equal(t, []string{tailscale, "203.0.113.0/24"}, cfg.Server.AllowedExternalNetworks)
	assert.Equal(t, append(config.DefaultPrivateNetworks(), tailscale, "203.0.113.0/24"), cfg.Server.ReceivableNetworks())
}

// TestLoadRejectsMisplacedNetworks は、家の外の範囲を家の中の項目に、家の中の範囲を家の外の項目に書いたら、
// 正しい項目を案内して起動しないことを確認する (#1759)。Tailscale と CGNAT の共有アドレス空間は、家の外とみなす。
func TestLoadRejectsMisplacedNetworks(t *testing.T) {
	t.Parallel()

	const (
		outside = `server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS): "%s" is outside the private networks of your home; ` +
			`to accept connections from it, put it in server.allowed_external_networks (KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS)`
		inside = `server.allowed_external_networks (KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS): "%s" is a private network of your home; ` +
			`put it in server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS)`
	)
	tests := []struct {
		name     string
		env      string
		networks string
		want     string
	}{
		{name: "tailscale in the private networks", env: envPrivateNetworks, networks: "192.168.0.0/16," + tailscale, want: fmt.Sprintf(outside, tailscale)},
		{name: "the whole internet in the private networks", env: envPrivateNetworks, networks: internet, want: fmt.Sprintf(outside, internet)},
		{name: "IPv6 internet in the private networks", env: envPrivateNetworks, networks: "::/0", want: fmt.Sprintf(outside, "::/0")},
		// 家の中の範囲と同じアドレスから始まる、それより広い範囲も、家の外とみなす。
		{name: "a supernet of a home network", env: envPrivateNetworks, networks: "10.0.0.0/7", want: fmt.Sprintf(outside, "10.0.0.0/7")},
		{name: "a supernet of 192.168.0.0/16", env: envPrivateNetworks, networks: "192.168.0.0/15", want: fmt.Sprintf(outside, "192.168.0.0/15")},
		{name: "a home network in the external networks", env: envExternalNetworks, networks: tailscale + ",192.168.1.0/24", want: fmt.Sprintf(inside, "192.168.1.0/24")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := config.Load("", lookup(map[string]string{envKeyURL: envURL, tt.env: tt.networks}))
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.want)
		})
	}
}

// TestLoadRejectsRenamedAllowedNetworks は、前のバージョンの server.allowed_networks が残っていたら、新しい項目を案内して起動しないことを確認する (#1759)。
func TestLoadRejectsRenamedAllowedNetworks(t *testing.T) {
	t.Parallel()

	const want = "server.allowed_networks (KOTATSU_SERVER_ALLOWED_NETWORKS) was split into server.allowed_private_networks"
	tests := []struct {
		name string
		yaml string
		env  map[string]string
	}{
		{name: "in the config file", yaml: "server:\n  allowed_networks: [192.168.0.0/16]\n", env: map[string]string{envKeyURL: envURL}},
		// 値を空にしたまま残していても、案内する。
		{name: "empty in the config file", yaml: "server:\n  allowed_networks:\n", env: map[string]string{envKeyURL: envURL}},
		{name: "in the environment", yaml: "", env: map[string]string{envKeyURL: envURL, "KOTATSU_SERVER_ALLOWED_NETWORKS": internet}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := ""
			if tt.yaml != "" {
				path = writeFile(t, t.TempDir(), "config.yaml", nativePaths(tt.yaml))
			}
			_, err := config.Load(path, lookup(nativeEnv(tt.env)))
			require.Error(t, err)
			assert.ErrorContains(t, err, want)
		})
	}
}
