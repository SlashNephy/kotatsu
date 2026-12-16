// Package config は、YAML の設定ファイルと KOTATSU_ で始まる環境変数から設定を読み込む。
package config

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config は起動に必要な設定。
//
// 各項目は、YAML のキーを _ でつないで大文字にした環境変数でも指定できる
// (database.url は KOTATSU_DATABASE_URL)。Secret 型の項目は、名前が _FILE で終わる
// 環境変数でファイルのパスを指定しても渡せる。
//
// required:"true" を付けた項目は、どこからも値が与えられなければ起動を止める。
type Config struct {
	// TimeZone は、表示のタイムゾーン (設計書 8.1)。IANA の名前 (Asia/Tokyo など) で書く。
	// 番組表の放送日、ルールの曜日と時間帯、録画のファイル名、通知の文の時刻を、このタイムゾーンで決める。
	TimeZone  string    `yaml:"time_zone"`
	Server    Server    `yaml:"server"`
	Metrics   Metrics   `yaml:"metrics"`
	Database  Database  `yaml:"database"`
	Telemetry Telemetry `yaml:"telemetry"`
	Storage   Storage   `yaml:"storage"`
	Tuner     Tuner     `yaml:"tuner"`
	Auth      Auth      `yaml:"auth"`
	// Captions は、録画の音声から字幕を自動生成するのに使う whisper.cpp とモデルの場所 (設計書 6.1、#1682)。
	Captions Captions `yaml:"captions"`
	Kyusu    Kyusu    `yaml:"kyusu"`
	// AnimeLinking は、アニメの番組と作品を結びつける連携の設定 (設計書 3.8)。
	AnimeLinking AnimeLinking `yaml:"anime_linking"`
	// AnimeRecords は、見たアニメを Annict と AniList に記録する設定 (#927)。
	AnimeRecords AnimeRecords `yaml:"anime_records"`
	// TMDB は、ドラマの番組を TMDB の作品と話に結びつける連携の設定 (#1651、設計書 3.9)。
	TMDB TMDB `yaml:"tmdb"`
	// Simkl は、見たドラマを Simkl に記録する連携の設定 (#1649、設計書 3.9)。
	Simkl Simkl `yaml:"simkl"`
	// Google は、Google Drive をライブラリとして接続する連携の設定 (#1902、設計書 5.8)。
	Google Google `yaml:"google"`
	// UpdateCheck は、新しいリリースを確認するかどうかの設定 (#506)。
	UpdateCheck UpdateCheck `yaml:"update_check"`
	// Backup は、定期のバックアップの出力先 (#1926、設計書 11.4)。
	Backup Backup `yaml:"backup"`
	// Ignored は、画面で設定するようになったので、読まずに無視した項目 (#1869)。起動するときに、ログで警告する。
	Ignored []IgnoredSetting `yaml:"-"`
}

// Backup は、nekonote が定期のバックアップの出力先の設定 (#1926、設計書 11.4)。
// 暗号化する公開鍵、間隔、残す世代の数は、管理者の画面で決める (設計書 11.2)。
type Backup struct {
	// Dir は、定期のバックアップを出力するディレクトリ。絶対パスで書く。nekonote でマウントする。
	// 空なら、画面で公開鍵を登録しても、定期のバックアップは書き出せず、失敗として画面に出す。
	Dir string `yaml:"dir"`
}

// UpdateCheck は、新しいリリースを確認する設定 (設計書 11.1)。
type UpdateCheck struct {
	// Enabled は、tenban が GitHub のリリースを 1 日に 1 回確認し、新しいバージョンを管理者に通知するかどうか。
	// 外部への通信になるので、既定では確認しない。
	Enabled bool `yaml:"enabled"`
}

// Server は tenban の HTTP サーバーの設定。
type Server struct {
	// Listen は待ち受けアドレス。
	Listen string `yaml:"listen"`
	// AllowedPrivateNetworks は、接続を受け付ける、家の中のプライベートアドレスの送信元のネットワーク (CIDR か IP アドレス) (設計書 9.5、#1759)。
	// 既定は DefaultPrivateNetworks のすべてで、家の中で受け付ける範囲を狭めるときに書き換える。家の外の範囲は書けない。
	// 環境変数では、カンマで区切って渡す。
	AllowedPrivateNetworks []string `yaml:"allowed_private_networks"`
	// AllowedExternalNetworks は、接続を受け付ける、家の外の送信元のネットワーク (CIDR か IP アドレス) (設計書 9.5、#1759)。
	// インターネットや、Tailscale と CGNAT の共有アドレス空間 (100.64.0.0/10) から受け付けるのは危険を伴うので、
	// 家の中の範囲とは別の項目に書かせ、書き間違いや、意味を知らずに広げてしまうことを防ぐ。既定は空。環境変数では、カンマで区切って渡す。
	AllowedExternalNetworks []string `yaml:"allowed_external_networks"`
	// TrustedProxies は、X-Forwarded-For などを信頼するリバースプロキシのネットワーク (CIDR か IP アドレス)。
	// ここに含まれない送信元から X-Forwarded-For が届いたら、設定方法を案内するエラーを返す。
	TrustedProxies []string `yaml:"trusted_proxies"`
	// ClientIPHeader は、信頼済みのプロキシから届いたリクエストで、送信元を読むヘッダー (X-Forwarded-For か X-Real-IP)。
	// X-Real-IP にすると、X-Forwarded-For を読まない。プロキシが X-Forwarded-For を設定し直さないと、送信元が書いた値が届くからである。
	ClientIPHeader string `yaml:"client_ip_header"`
	// AllowedHosts は、受け付ける Host のホスト名 (ポートを除く) (設計書 9.5)。DNS リバインディングで、外部のサイトの
	// オリジンから届いたリクエストを拒むのに使う。IP アドレスと localhost は、いつも受け付ける。
	// 空なら、どの Host も受け付ける。環境変数では、カンマで区切って渡す。
	AllowedHosts []string `yaml:"allowed_hosts"`
	// DeniedDestinationNetworks は、外部が示した URL へ接続するとき (データ放送の中継、画像の取得など) に、インターネットのアドレスでも
	// 接続を拒否するネットワーク (CIDR か IP アドレス) (設計書 7.4、#2827)。LAN の機器が持つグローバルな IPv6 アドレスの範囲を書く。
	// 自身のインターフェースと同じネットワークは、書かなくても拒否する。環境変数では、カンマで区切って渡す。
	DeniedDestinationNetworks []string `yaml:"denied_destination_networks"`
	// AdvertiseHost は、インスタンスの登録簿に載せる、ほかのインスタンスからこのインスタンスに届くホスト (設計書 1.2)。
	// 空なら、待ち受けのホストを使い、全アドレスで待ち受けるならホスト名を使う。
	// Kubernetes では、ホスト名で Pod に届かないので、Pod の IP を渡す。
	AdvertiseHost string `yaml:"advertise_host"`
}

const (
	// ClientIPHeaderXForwardedFor は、X-Forwarded-For から送信元を読む。無ければ X-Real-IP を読む。
	ClientIPHeaderXForwardedFor = "X-Forwarded-For"
	// ClientIPHeaderXRealIP は、X-Real-IP だけから送信元を読む。
	ClientIPHeaderXRealIP = "X-Real-IP"
)

// DefaultPrivateNetworks は、家の中のプライベートアドレスのネットワーク。接続を受け付ける送信元の既定値にする (設計書 9.5)。
// RFC 1918 のアドレス、ループバック、IPv6 のユニークローカルアドレスとリンクローカルアドレス。
// Tailscale が使う 100.64.0.0/10 は含めない (#1758)。tailnet を共有した相手や、同じ ISP の CGNAT (RFC 6598) の中からも届くためである。
func DefaultPrivateNetworks() []string {
	return []string{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8",
		"::1/128", "fc00::/7", "fe80::/10",
	}
}

// Metrics は /metrics の設定。
type Metrics struct {
	// Listen は /metrics の待ち受けアドレス。API とは別のアドレスで公開する。既定はループバック (127.0.0.1:9090)。
	Listen string `yaml:"listen"`
	// Pprof なら、同じ待ち受けで /debug/pprof/ を返す (#1959)。プロセスの中を調査するときだけ有効にする。
	// 認証をかけないので、待ち受けを外に出している構成では有効にしない。
	Pprof bool `yaml:"pprof"`
}

// ListensOnLoopback は、/metrics をループバックだけで待ち受けるか (同じホストからしか届かないか) を返す。
func (m *Metrics) ListensOnLoopback() bool {
	host, _, err := net.SplitHostPort(m.Listen)
	if err != nil {
		return false
	}
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)

	return err == nil && addr.Unmap().IsLoopback()
}

// Database は PostgreSQL への接続の設定。
type Database struct {
	// URL は接続先。パスワードを含みうるので秘密情報として扱う。
	URL Secret `required:"true" yaml:"url"`
	// Pooler は、PgBouncer などのトランザクションプーリングを経由して接続するかどうか。
	// 経由する場合は LISTEN が使えないので、変更通知やジョブの取得をポーリングだけで行う。
	Pooler bool `yaml:"pooler"`
}

// Telemetry は OpenTelemetry の設定。
type Telemetry struct {
	// OTLPEndpoint は、トレースを送る OTLP/HTTP の送信先のベースの URL (http://collector:4318 など)。
	// OTEL_EXPORTER_OTLP_ENDPOINT と同じく、トレースは /v1/traces を付けた URL に送る。
	// 空ならトレースを送らない。
	OTLPEndpoint string `yaml:"otlp_endpoint"`
	// OTLPMetricsEndpoint は、メトリクスを送る OTLP の送信先 (https://otlp.mackerelio.com:4317 など、設計書 11.3)。
	// http:// なら暗号化せずに送る。空ならメトリクスを送らない。
	OTLPMetricsEndpoint string `yaml:"otlp_metrics_endpoint"`
	// OTLPMetricsProtocol は、メトリクスの送り方 (OTLPProtocolGRPC か OTLPProtocolHTTP)。
	OTLPMetricsProtocol string `yaml:"otlp_metrics_protocol"`
	// OTLPMetricsHeaders は、送るたびに付けるヘッダー。OTEL_EXPORTER_OTLP_HEADERS と同じく「名前=値」をカンマでつなぐ。
	// Mackerel の API キーのような秘密情報を含むので、Secret にする。
	OTLPMetricsHeaders Secret `yaml:"otlp_metrics_headers"`
	// OTLPMetricsIntervalSeconds は、メトリクスを送る間隔 (秒)。
	OTLPMetricsIntervalSeconds int `yaml:"otlp_metrics_interval_seconds"`
	// OTLPMetricsExclude は、OTLP で送らないメトリクスの名前のパターン (path.Match の形)。/metrics には影響しない。
	OTLPMetricsExclude []string `yaml:"otlp_metrics_exclude"`
}

// OTLP でメトリクスを送る方法。
const (
	// OTLPProtocolGRPC は、OTLP/gRPC。
	OTLPProtocolGRPC = "grpc"
	// OTLPProtocolHTTP は、OTLP/HTTP で protobuf を送る。
	OTLPProtocolHTTP = "http/protobuf"
)

// OTLPMetricsHeaderMap は、OTLPMetricsHeaders を、ヘッダーの名前から値への対応にして返す。
func (t *Telemetry) OTLPMetricsHeaderMap() (map[string]string, error) {
	return parseMap(t.OTLPMetricsHeaders.Value())
}

// Storage は保存先プール (kago) の設定 (設計書 5.6)。
type Storage struct {
	// Pools は、プール ID からマウント先のディレクトリへの対応。
	// 録画のパスは「プール ID ＋ プール内の相対パス」で DB に記録するので、ロールごとにマウント先が違っていてもよい。
	// 環境変数では、KOTATSU_STORAGE_POOLS=main=/mnt/main,sub=/mnt/sub のように「ID=パス」をカンマで区切って渡す。
	Pools map[string]string `yaml:"pools"`
	// PoolOrder は、Pools を書いた順のプール ID。優先順位が同じプールは、この順に選ぶ (設計書 5.6)。
	// 対応 (map) では順が失われるので、読み込むときに設定ファイルか環境変数から求める。
	PoolOrder []string `yaml:"-"`
	// DataDir は、録画の生成物 (インデックス、代表画像、プレビュー画像) を、セグメントのファイルの ID ごとに置くディレクトリ (設計書 5.6)。
	// プールを設定するロールでは必ず設定する。プールをマウントするロール (mikan、nekonote、tenban、kyusu) で、同じディレクトリをマウントする。
	DataDir string `yaml:"data_dir"`
	// TimeshiftDir は、タイムシフトのバッファ (放送を一定時間だけ残すチャンクのファイル) を置くディレクトリ。
	// 絶対パスで書く。設定するなら DataDir も要る。空なら、タイムシフトのどの処理も動かない。
	TimeshiftDir string `yaml:"timeshift_dir"`
	// Libraries は、録画として登録していない TS を、ファイラーで選んで再生してよいフォルダ (ライブラリ) の、名前からディレクトリへの対応 (#1734)。
	// 保存先プールは、ここに書かなくてもライブラリとして見せる。名前はプール ID と同じ規則で、プール ID と重ねられない。
	// 環境変数では、KOTATSU_STORAGE_LIBRARIES=anime=/mnt/anime,backup=/mnt/backup のように「名前=パス」をカンマで区切って渡す。
	// シークのインデックスをデータディレクトリに置くので、設定するなら DataDir も要る。
	Libraries map[string]string `yaml:"libraries"`
}

// チューナーサーバーの種類 (Tuner.Kind、設計書 3.1)。
const (
	// TunerKindMirakurun は、Mirakurun 互換の API を持つチューナーサーバー (Mirakurun、mirakc、Mahiron)。
	TunerKindMirakurun = "mirakurun"
	// TunerKindEDCB は、EDCB の EpgTimerSrv (#1258)。
	TunerKindEDCB = "edcb"
)

// Tuner はチューナーサーバーの設定 (設計書 3.1)。
type Tuner struct {
	// Kind はチューナーサーバーの種類。TunerKindMirakurun (既定) か TunerKindEDCB。
	Kind string `yaml:"kind"`
	// URL はチューナーサーバーの URL (http://mirakurun:40772/ など)。BASIC 認証の資格情報を含めてよい。
	// 資格情報を含みうるので秘密情報として扱う。空なら、neko は EPG を同期しない。Kind が TunerKindMirakurun のときだけ使う。
	URL Secret `yaml:"url"`
	// EDCB は、Kind が TunerKindEDCB のときの設定 (#1530)。
	EDCB EDCB `yaml:"edcb"`
}

// EDCB は、チューナーサーバーに EDCB を使うときの設定 (#1530)。
type EDCB struct {
	// Address は、EpgTimerSrv の TCP の待ち受け (host:port)。ポートを省けば 4510。
	// CtrlCmd の TCP には、パスワードも TLS もないので、資格情報の設定はない。
	Address string `yaml:"address"`
	// NetworkTVIDStart と NetworkTVIDCount は、Kotatsu が使う NetworkTV の ID の範囲 [Start, Start+Count)。
	// ID は EpgTimerSrv 全体で 1 つの名前空間なので、ほかのクライアント (KonomiTV は 500 から、EpgTimer の視聴や
	// TVTest は小さい番号) と重ならないようにする。
	NetworkTVIDStart int `yaml:"network_tv_id_start"`
	NetworkTVIDCount int `yaml:"network_tv_id_count"`
	// BonDrivers は、Kotatsu がライブと録画に使う BonDriver の名前 (BonDriver_mirakc.dll など)。EpgTimerSrv.ini の [TVTEST] に
	// 並べたものと同じにする。NetworkTV は、そこに並べた BonDriver しか使わないが、EpgTimerSrv はその一覧を返さないので、
	// 設定で教える (#1532)。空なら、すべてのチューナーを使えるとみなす。
	BonDrivers []string `yaml:"bon_drivers"`
}

const (
	// DefaultEDCBNetworkTVIDStart と DefaultEDCBNetworkTVIDCount は、NetworkTV の ID の範囲の既定 (付録 A)。
	// KonomiTV (500 から) と EpgTimer の視聴 (小さい番号) から離した、1000 から 32 個にする。
	DefaultEDCBNetworkTVIDStart = 1000
	DefaultEDCBNetworkTVIDCount = 32
	// maxEDCBNetworkTVID は、NetworkTV の ID の上限。EpgTimerSrv は int で持つ。
	maxEDCBNetworkTVID = math.MaxInt32
	// maxEDCBNetworkTVIDCount は、NetworkTV の ID の数の上限。チューナーの数より十分に多ければよい。
	maxEDCBNetworkTVIDCount = 1000
)

// UsesTunerServer は、設定から、Kotatsu が使えるチューナーサーバーがあるかどうかを返す。
func (t *Tuner) UsesTunerServer() bool {
	switch t.Kind {
	case TunerKindMirakurun:
		return t.URL.Value() != ""
	case TunerKindEDCB:
		return t.EDCB.Address != ""
	default:
		return false
	}
}

func (t *Tuner) validate() []error {
	var errs []error
	switch t.Kind {
	case TunerKindMirakurun:
		if err := validateSecretHTTPURL(t.URL); err != nil {
			errs = append(errs, fieldError("tuner.url", err))
		}
	case TunerKindEDCB:
		if t.URL.Value() != "" {
			errs = append(errs, fieldError("tuner.url", errors.New("must be empty when tuner.kind is edcb; set tuner.edcb.address instead")))
		}
		if err := validateEDCBAddress(t.EDCB.Address); err != nil {
			errs = append(errs, fieldError("tuner.edcb.address", err))
		}
		if start := t.EDCB.NetworkTVIDStart; start < 1 || start > maxEDCBNetworkTVID {
			errs = append(errs, fieldError("tuner.edcb.network_tv_id_start", fmt.Errorf("must be between 1 and %d", maxEDCBNetworkTVID)))
		}
		if count := t.EDCB.NetworkTVIDCount; count < 1 || count > maxEDCBNetworkTVIDCount {
			errs = append(errs, fieldError("tuner.edcb.network_tv_id_count", fmt.Errorf("must be between 1 and %d", maxEDCBNetworkTVIDCount)))
		} else if t.EDCB.NetworkTVIDStart > maxEDCBNetworkTVID-count+1 {
			errs = append(errs, fieldError("tuner.edcb.network_tv_id_count", fmt.Errorf("the IDs must not exceed %d", maxEDCBNetworkTVID)))
		}
	default:
		errs = append(errs, fieldError("tuner.kind", fmt.Errorf("must be %s or %s", TunerKindMirakurun, TunerKindEDCB)))
	}

	return errs
}

// validateEDCBAddress は、EpgTimerSrv の待ち受けが、host か host:port の形かを検査する。
func validateEDCBAddress(address string) error {
	if address == "" {
		return errors.New("is required when tuner.kind is edcb")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		// ポートを省いた形 (例: 192.168.1.10、::1)。コロンを含むなら、IPv6 のアドレスに限る。
		if _, parseErr := netip.ParseAddr(address); strings.Contains(address, ":") && parseErr != nil {
			return errors.New("must be a host or host:port such as 192.168.1.10:4510; write an IPv6 address with a port as [::1]:4510")
		}
		host, port = address, "4510"
	}
	if host == "" || strings.ContainsAny(host, "/ ") {
		return errors.New("must be a host or host:port such as 192.168.1.10:4510")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return errors.New("must have a port between 1 and 65535")
	}

	return nil
}

// Captions は、録画の音声から字幕を自動生成するのに使う、whisper.cpp とモデルの場所 (設計書 6.1、#1682)。nekonote が使う。
// 生成には whisper.cpp の whisper-cli とモデル (ggml の形式) を使う。whisper-cli は -ffmpeg のイメージに入れる。モデルはイメージに入れず、
// 管理者が画面からデータディレクトリの既定の場所にダウンロードするか、手で置いて、ここに場所を書く。
// どれも nekonote のファイルシステムのパスなので、画面ではなく設定に置く (#1869)。スレッドの数は、画面で決める。
type Captions struct {
	// WhisperCommand は、whisper.cpp の whisper-cli のパス。空なら、PATH から whisper-cli を探す。
	WhisperCommand string `yaml:"whisper_command"`
	// WhisperModel は、whisper.cpp のモデル (ggml の形式) のパス。空なら、データディレクトリの whisper/ggml-model.bin にする。
	WhisperModel string `yaml:"whisper_model"`
	// VADCommand は、whisper.cpp の whisper-vad-speech-segments のパス。空なら、PATH から探す。
	// VAD は任意で、置いていれば、字幕の時刻を声のある区間に合わせる。
	VADCommand string `yaml:"vad_command"`
	// VADModel は、Silero VAD のモデル (ggml の形式) のパス。空なら、データディレクトリの whisper/ggml-silero-vad.bin にする。
	VADModel string `yaml:"vad_model"`
}

// kyusu が映像のエンコードに使うエンコーダー (設計書 7.3)。
const (
	// EncoderX264 は、ソフトウェアの x264 (HEVC では x265)。GPU がなくても動く。
	EncoderX264 = "x264"
	// EncoderVAAPI は、VAAPI (Intel と AMD の GPU)。
	EncoderVAAPI = "vaapi"
	// EncoderQSV は、Intel Quick Sync Video。
	EncoderQSV = "qsv"
	// EncoderNVENC は、NVIDIA NVENC。
	EncoderNVENC = "nvenc"
)

// AnimeLinking は、アニメの番組と作品を結びつける連携の設定 (設計書 3.8)。連携するかどうかは、管理者が画面で決める。
type AnimeLinking struct {
	// ArmURL は、作品 ID の対応を取り込む、arm の arm.json と同じ形の JSON の URL。空なら kawaiioverflow/arm の arm.json にする。
	// 自分で作った対応を、公開しない場所に置いて取り込むときに使う。資格情報を含みうるので秘密情報として扱う。
	ArmURL Secret `yaml:"arm_url"`
}

// TMDB は、ドラマの番組を TMDB の作品と話に結びつける連携の設定 (#1651、設計書 3.9)。
// 連携するかどうかと、TMDB の API の読み取りアクセストークンは、管理者が連携の画面で決める。
type TMDB struct {
	// URL は、TMDB の API を向ける先のオリジン。空なら https://api.themoviedb.org にする。
	// 本物の API の代わりに、検証用のサーバーへ向けるときだけ使う。
	URL string `yaml:"url"`
}

// Simkl は、見たドラマを Simkl に記録し、Simkl のウォッチリストを取り込む連携の設定 (#1649、設計書 3.9)。
// アプリのクライアント ID とシークレットは、管理者が連携の画面で登録する。
type Simkl struct {
	// URL は、Simkl の画面と API を向ける先のオリジン。空なら https://simkl.com と https://api.simkl.com にする。
	// 本物の Simkl の代わりに、検証用のサーバーへ向けるときだけ使う。
	URL string `yaml:"url"`
}

// Google は、Google の連携の設定 (#1902)。OAuth クライアントと、Google Drive の接続は、管理者が連携の画面で決める。
type Google struct {
	// URL は、Google の認可の画面、トークンの API、Drive API を向ける先のオリジン。空なら https://accounts.google.com、
	// https://oauth2.googleapis.com、https://www.googleapis.com にする。本物の Google の代わりに、検証用のサーバーへ向けるときだけ使う。
	URL string `yaml:"url"`
}

// AnimeRecords は、見たアニメを記録する先の設定 (#927)。どの記録先と連携するかは、管理者が画面で決める。
type AnimeRecords struct {
	// AnnictURL は、Annict の画面と API を向ける先のオリジン。空なら https://annict.com と https://api.annict.com にする。
	// 本物の記録先の代わりに、検証用のサーバーへ向けるときだけ使う。
	AnnictURL string `yaml:"annict_url"`
	// AniListURL は、AniList の画面と API を向ける先のオリジン。空なら https://anilist.co と https://graphql.anilist.co にする。
	// 本物の記録先の代わりに、検証用のサーバーへ向けるときだけ使う。
	AniListURL string `yaml:"anilist_url"`
	// JikanURL は、Jikan (MyAnimeList の非公式 API) の API を向ける先の URL。空なら https://api.jikan.moe/v4 にする (#1315)。
	// 本物の API の代わりに、検証用のサーバーへ向けるときだけ使う。
	JikanURL string `yaml:"jikan_url"`
}

// validate は、anime_records の値の形式を検査する。
func (a *AnimeRecords) validate() []error {
	errs := []error{}
	if err := validateHTTPURL(a.AnnictURL); err != nil {
		errs = append(errs, fieldError("anime_records.annict_url", err))
	}
	if err := validateHTTPURL(a.AniListURL); err != nil {
		errs = append(errs, fieldError("anime_records.anilist_url", err))
	}
	if err := validateHTTPURL(a.JikanURL); err != nil {
		errs = append(errs, fieldError("anime_records.jikan_url", err))
	}

	return errs
}

// Kyusu は、kyusu のトランスコードの設定 (設計書 7.3)。
// kyusu は FFmpeg と tsreadex を使うので、FFmpeg の入ったイメージ (-ffmpeg) を使うか、PATH に入れる。
type Kyusu struct {
	// Encoder は、映像のエンコーダー (x264、vaapi、qsv、nvenc のどれか)。既定は x264。
	Encoder string `yaml:"encoder"`
	// VAAPIDevice は、VAAPI と QSV で使うデバイス。QSV でも、映像の復号と縮小は VAAPI でする (#1999)。
	VAAPIDevice string `yaml:"vaapi_device"`
	// WorkDir は、HLS のセグメントを置く一時領域。Kubernetes では emptyDir を指す。空なら、OS の一時ディレクトリの下に作る。
	WorkDir string `yaml:"work_dir"`
}

// Auth は認証の設定 (設計書 9.3)。
type Auth struct {
	// SecretKey はアプリの秘密キー (設計書 8.4)。TOTP の秘密キーなどを暗号化して DB に保存するのに使う。
	// 32 バイト以上のランダムな文字列にする (openssl rand -base64 48 など)。tenban は、これがないと起動しない。
	// 変えると、暗号化して保存した値を読めなくなる。
	SecretKey Secret `yaml:"secret_key"`
	HIBP      HIBP   `yaml:"hibp"`
	OIDC      OIDC   `yaml:"oidc"`
}

// OIDC は、OpenID Connect の IdP でのログインの設定 (設計書 9.4)。Issuer が空なら、OIDC でのログインを受け付けない。
type OIDC struct {
	// Issuer は IdP の issuer の URL。/.well-known/openid-configuration から、エンドポイントを取得する。
	Issuer       string `yaml:"issuer"`
	ClientID     string `yaml:"client_id"`
	ClientSecret Secret `yaml:"client_secret"`
	// RedirectURL は、IdP に登録したリダイレクト URI。空なら、接続したオリジンに /internal/auth/oidc/callback を付けたものにする。
	RedirectURL string `yaml:"redirect_url"`
	// Scopes は、IdP に求めるスコープ。openid は必ず含める。環境変数では、カンマで区切って渡す。
	Scopes []string `yaml:"scopes"`
	// DisplayName は、ログインの画面のボタンに出す IdP の名前。
	DisplayName string `yaml:"display_name"`
	// UsernameClaim は、自動で作るユーザーのユーザー名にする claim。
	UsernameClaim string     `yaml:"username_claim"`
	AutoCreate    AutoCreate `yaml:"auto_create"`
}

// AutoCreate は、OIDC で初めてログインしたユーザーを自動で作る設定 (設計書 9.4)。
//
// 有効にしても、GroupsClaim のグループのどれかが、AdminGroups、MemberGroups、ViewerGroups のどれかに含まれる
// ユーザーだけを作る。ロールは、含まれる中で最も強いものにする。ロールは作るときだけ決め、後のログインでは変えない。
type AutoCreate struct {
	Enabled bool `yaml:"enabled"`
	// GroupsClaim は、ユーザーのグループを入れた claim。文字列の配列か、1 つの文字列を受け付ける。
	GroupsClaim string `yaml:"groups_claim"`
	// 環境変数では、カンマで区切って渡す。
	AdminGroups  []string `yaml:"admin_groups"`
	MemberGroups []string `yaml:"member_groups"`
	ViewerGroups []string `yaml:"viewer_groups"`
}

// HIBP は、パスワードを設定するときに、Have I Been Pwned に漏洩済みかを照会する設定 (設計書 9.3)。
// 照会するかどうかは、管理者が画面で決める (#1869)。
type HIBP struct {
	// URL は Pwned Passwords の API。空なら https://api.pwnedpasswords.com にする。
	// 本物の API の代わりに、検証用のサーバーへ向けるときだけ使う。
	URL string `yaml:"url"`
}

// MinSecretKeyLength は、アプリの秘密キーの長さ (バイト) の下限。
const MinSecretKeyLength = 32

// DefaultTimeZone は、表示のタイムゾーンの既定値 (設計書の付録 A)。
const DefaultTimeZone = "Asia/Tokyo"

// Location は、表示のタイムゾーンを返す。タイムゾーンのデータは、バイナリに埋め込む (time/tzdata)。
func (c *Config) Location() (*time.Location, error) {
	location, err := time.LoadLocation(c.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("failed to load the time zone %s: %w", c.TimeZone, err)
	}

	return location, nil
}

// Default は既定値を入れた設定を返す。
func Default() *Config {
	return &Config{
		TimeZone: DefaultTimeZone,
		Server: Server{
			Listen:                 ":8080",
			AdvertiseHost:          "",
			AllowedPrivateNetworks: DefaultPrivateNetworks(),
			// 家の外のネットワークから受け付けるのは、別の項目に書いて明示させる (#1759)。
			AllowedExternalNetworks:   []string{},
			TrustedProxies:            []string{},
			ClientIPHeader:            ClientIPHeaderXForwardedFor,
			AllowedHosts:              []string{},
			DeniedDestinationNetworks: []string{},
		},
		Metrics: Metrics{
			// 認証も送信元の制限もないので、既定ではループバックで待ち受ける (#2379)。
			Listen: "127.0.0.1:9090",
			Pprof:  false,
		},
		Database: Database{
			URL:    "",
			Pooler: false,
		},
		Telemetry: Telemetry{
			OTLPEndpoint:               "",
			OTLPMetricsEndpoint:        "",
			OTLPMetricsProtocol:        OTLPProtocolGRPC,
			OTLPMetricsHeaders:         "",
			OTLPMetricsIntervalSeconds: 60,
			OTLPMetricsExclude:         []string{},
		},
		UpdateCheck: UpdateCheck{
			Enabled: false,
		},
		Backup:  Backup{Dir: ""},
		Ignored: []IgnoredSetting{},
		Storage: Storage{
			Pools:        map[string]string{},
			PoolOrder:    []string{},
			DataDir:      "",
			TimeshiftDir: "",
			Libraries:    map[string]string{},
		},
		Tuner: Tuner{
			Kind: TunerKindMirakurun,
			URL:  "",
			EDCB: EDCB{Address: "", NetworkTVIDStart: DefaultEDCBNetworkTVIDStart, NetworkTVIDCount: DefaultEDCBNetworkTVIDCount, BonDrivers: []string{}},
		},
		Auth: Auth{
			SecretKey: "",
			HIBP:      HIBP{URL: ""},
			OIDC: OIDC{
				Issuer: "", ClientID: "", ClientSecret: "", RedirectURL: "",
				Scopes: []string{"openid", "profile", "email"}, DisplayName: "OIDC", UsernameClaim: "preferred_username",
				AutoCreate: AutoCreate{
					Enabled: false, GroupsClaim: "groups", AdminGroups: []string{}, MemberGroups: []string{}, ViewerGroups: []string{},
				},
			},
		},
		Captions:     Captions{WhisperCommand: "", WhisperModel: "", VADCommand: "", VADModel: ""},
		Kyusu:        Kyusu{Encoder: EncoderX264, VAAPIDevice: "/dev/dri/renderD128", WorkDir: ""},
		AnimeLinking: AnimeLinking{ArmURL: ""},
		AnimeRecords: AnimeRecords{AnnictURL: "", AniListURL: "", JikanURL: ""},
		TMDB:         TMDB{URL: ""},
		Simkl:        Simkl{URL: ""},
		Google:       Google{URL: ""},
	}
}

// ReceivableNetworks は、接続を受け付ける送信元のネットワーク (家の中と外の範囲を合わせたもの) を返す。
func (s *Server) ReceivableNetworks() []string {
	return slices.Concat(s.AllowedPrivateNetworks, s.AllowedExternalNetworks)
}

// validate は server の値の形式を検査する。
func (s *Server) validate() []error {
	errs := []error{}
	if err := validateListen(s.Listen); err != nil {
		errs = append(errs, fieldError("server.listen", err))
	}
	if err := validateNetworks(s.AllowedPrivateNetworks); err != nil {
		errs = append(errs, fieldError("server.allowed_private_networks", err))
	} else if network, ok := firstOutsideHome(s.AllowedPrivateNetworks, false); ok {
		errs = append(errs, fieldError("server.allowed_private_networks", fmt.Errorf(
			"%q is outside the private networks of your home; to accept connections from it, "+
				"put it in server.allowed_external_networks (KOTATSU_SERVER_ALLOWED_EXTERNAL_NETWORKS)", network)))
	}
	if err := validateNetworks(s.AllowedExternalNetworks); err != nil {
		errs = append(errs, fieldError("server.allowed_external_networks", err))
	} else if network, ok := firstOutsideHome(s.AllowedExternalNetworks, true); ok {
		errs = append(errs, fieldError("server.allowed_external_networks", fmt.Errorf(
			"%q is a private network of your home; put it in server.allowed_private_networks (KOTATSU_SERVER_ALLOWED_PRIVATE_NETWORKS)", network)))
	}
	if err := validateNetworks(s.TrustedProxies); err != nil {
		errs = append(errs, fieldError("server.trusted_proxies", err))
	}
	if !slices.Contains([]string{ClientIPHeaderXForwardedFor, ClientIPHeaderXRealIP}, s.ClientIPHeader) {
		errs = append(errs, fieldError("server.client_ip_header", errors.New("must be X-Forwarded-For or X-Real-IP")))
	}
	if err := validateNetworks(s.DeniedDestinationNetworks); err != nil {
		errs = append(errs, fieldError("server.denied_destination_networks", err))
	}
	for _, host := range s.AllowedHosts {
		if host == "" || strings.ContainsAny(host, ":/ ") {
			errs = append(errs, fieldError("server.allowed_hosts", fmt.Errorf("%q must be a host name without a scheme, port, or path", host)))
		}
	}

	return errs
}

// firstOutsideHome は、networks のうち、家の中のネットワーク (DefaultPrivateNetworks のどれか) に収まる (inside が true)、
// または収まらない (inside が false) 最初の範囲を返す。家の中の範囲と同じアドレスから始まる、それより広い範囲は、収まらないとみなす。
// networks は、validateNetworks で確認した後に渡す。
func firstOutsideHome(networks []string, inside bool) (string, bool) {
	prefixes, err := ParseNetworks(networks)
	if err != nil {
		return "", false
	}
	home, err := ParseNetworks(DefaultPrivateNetworks())
	if err != nil {
		return "", false
	}
	for i, prefix := range prefixes {
		contained := slices.ContainsFunc(home, func(network netip.Prefix) bool {
			return network.Bits() <= prefix.Bits() && network.Contains(prefix.Addr())
		})
		if contained == inside {
			return networks[i], true
		}
	}

	return "", false
}

// validate は値の形式を検査する。必須の項目の検査は読み込みの段階で済ませている。
func (c *Config) validate() error {
	errs := c.Server.validate()
	// time.LoadLocation は、空の名前を UTC とみなすので、空も誤りにする。
	if _, err := time.LoadLocation(c.TimeZone); c.TimeZone == "" || err != nil {
		errs = append(errs, fieldError("time_zone", errors.New("must be an IANA time zone name such as Asia/Tokyo")))
	}
	if err := validateListen(c.Metrics.Listen); err != nil {
		errs = append(errs, fieldError("metrics.listen", err))
	}
	if err := validateDatabaseURL(c.Database.URL); err != nil {
		errs = append(errs, fieldError("database.url", err))
	}
	errs = append(errs, c.Tuner.validate()...)
	if err := validateSecretHTTPURL(c.AnimeLinking.ArmURL); err != nil {
		errs = append(errs, fieldError("anime_linking.arm_url", err))
	}
	if err := validateHTTPURL(c.Telemetry.OTLPEndpoint); err != nil {
		errs = append(errs, fieldError("telemetry.otlp_endpoint", err))
	}
	errs = append(errs, c.Telemetry.validateMetrics()...)
	if key := c.Auth.SecretKey.Value(); key != "" && len(key) < MinSecretKeyLength {
		errs = append(errs, fieldError("auth.secret_key", fmt.Errorf("must be at least %d bytes", MinSecretKeyLength)))
	}
	if err := validateHTTPURL(c.Auth.HIBP.URL); err != nil {
		errs = append(errs, fieldError("auth.hibp.url", err))
	}
	errs = append(errs, c.Auth.OIDC.validate()...)
	errs = append(errs, c.AnimeRecords.validate()...)
	if err := validateHTTPURL(c.TMDB.URL); err != nil {
		errs = append(errs, fieldError("tmdb.url", err))
	}
	if err := validateHTTPURL(c.Simkl.URL); err != nil {
		errs = append(errs, fieldError("simkl.url", err))
	}
	if err := validateHTTPURL(c.Google.URL); err != nil {
		errs = append(errs, fieldError("google.url", err))
	}
	if !slices.Contains([]string{EncoderX264, EncoderVAAPI, EncoderQSV, EncoderNVENC}, c.Kyusu.Encoder) {
		errs = append(errs, fieldError("kyusu.encoder", errors.New("must be one of x264, vaapi, qsv, nvenc")))
	}
	errs = append(errs, c.Storage.validate()...)
	if err := c.validateBackupDir(); err != nil {
		errs = append(errs, fieldError("backup.dir", err))
	}

	return errors.Join(errs...)
}

// validate は、保存先プール、データディレクトリ、タイムシフトのディレクトリ、ライブラリを検査する。
func (s *Storage) validate() []error {
	errs := []error{}
	for _, id := range slices.Sorted(maps.Keys(s.Pools)) {
		if err := validatePool(id, s.Pools[id]); err != nil {
			errs = append(errs, fieldError("storage.pools", err))
		}
	}
	if err := s.validateDataDir(); err != nil {
		errs = append(errs, fieldError("storage.data_dir", err))
	}
	if err := s.validateTimeshiftDir(); err != nil {
		errs = append(errs, fieldError("storage.timeshift_dir", err))
	}
	for _, name := range slices.Sorted(maps.Keys(s.Libraries)) {
		if err := s.validateLibrary(name); err != nil {
			errs = append(errs, fieldError("storage.libraries", err))
		}
	}

	return errs
}

// validateBackupDir は、定期のバックアップを出力するディレクトリを検査する。空なら、定期のバックアップを出力しないので何も求めない。
// データディレクトリ、タイムシフトのディレクトリ、プールと重なると、DB にないファイルを探す機能や容量の管理がバックアップを触るので、重なりを拒む。
func (c *Config) validateBackupDir() error {
	dir := c.Backup.Dir
	switch {
	case dir == "":
		return nil
	case !filepath.IsAbs(dir):
		return errors.New("must be an absolute path")
	case c.Storage.DataDir != "" && overlaps(dir, c.Storage.DataDir):
		return errors.New("must not be the same as, inside, or a parent of storage.data_dir")
	case c.Storage.TimeshiftDir != "" && overlaps(dir, c.Storage.TimeshiftDir):
		return errors.New("must not be the same as, inside, or a parent of storage.timeshift_dir")
	}
	for _, id := range slices.Sorted(maps.Keys(c.Storage.Pools)) {
		if overlaps(dir, c.Storage.Pools[id]) {
			return fmt.Errorf("must not be the same as, inside, or a parent of the mount point of pool %q", id)
		}
	}

	return nil
}

// validateDataDir は、データディレクトリを検査する。プールを設定するロールでは、生成物を置くので必ず要る。
func (s *Storage) validateDataDir() error {
	switch {
	case s.DataDir == "" && len(s.Pools) > 0:
		return errors.New("is required when storage.pools is set")
	case s.DataDir != "" && !filepath.IsAbs(s.DataDir):
		return errors.New("must be an absolute path")
	default:
		return nil
	}
}

// validateTimeshiftDir は、タイムシフトのディレクトリを検査する。空なら、タイムシフトを使わないので何も求めない。
// データディレクトリやプールと重なると、容量の管理や DB にないファイルを探す機能がチャンクを触るので、重なりを拒む (設計書 5.7)。
func (s *Storage) validateTimeshiftDir() error {
	switch {
	case s.TimeshiftDir == "":
		return nil
	case !filepath.IsAbs(s.TimeshiftDir):
		return errors.New("must be an absolute path")
	case s.DataDir == "":
		return errors.New("requires storage.data_dir")
	case overlaps(s.TimeshiftDir, s.DataDir):
		return errors.New("must not be the same as, inside, or a parent of storage.data_dir")
	}
	for _, id := range slices.Sorted(maps.Keys(s.Pools)) {
		if overlaps(s.TimeshiftDir, s.Pools[id]) {
			return fmt.Errorf("must not be the same as, inside, or a parent of the mount point of pool %q", id)
		}
	}

	return nil
}

// validateLibrary は、ライブラリ name を検査する (#1734)。名前はプール ID と同じ規則にし、プール ID と同じ名前は拒む。
// プールは、そのままライブラリとして見せるので、同じ名前だとどちらを指すか分からないからである。
// インデックスをデータディレクトリに置くので、データディレクトリが要る。データディレクトリとタイムシフトのディレクトリと重なるものは拒む。
// インデックスやチャンクのファイルを、ファイラーから見せないためである。
func (s *Storage) validateLibrary(name string) error {
	dir := s.Libraries[name]
	_, pool := s.Pools[name]
	switch {
	case !IsValidPoolID(name):
		return fmt.Errorf("library name %q must consist of lowercase letters, digits, - and _ (up to 63 characters)", name)
	case pool:
		return fmt.Errorf("library name %q is already used by a storage pool; pools are shown as libraries without listing them here", name)
	case !filepath.IsAbs(dir):
		return fmt.Errorf("directory of library %q must be an absolute path", name)
	case s.DataDir == "":
		return fmt.Errorf("library %q requires storage.data_dir to keep the seek index", name)
	case overlaps(dir, s.DataDir):
		return fmt.Errorf("directory of library %q must not be the same as, inside, or a parent of storage.data_dir", name)
	case s.TimeshiftDir != "" && overlaps(dir, s.TimeshiftDir):
		return fmt.Errorf("directory of library %q must not be the same as, inside, or a parent of storage.timeshift_dir", name)
	default:
		return nil
	}
}

// overlaps は、絶対パスの a と b が、同じディレクトリか、一方が他方の中にあるかを返す。相対パスなら、重ならないとみなす。
// 名前の先頭が同じだけの別のディレクトリ (/mnt/main と /mnt/main2) は重ならない。
func overlaps(a, b string) bool {
	if !filepath.IsAbs(a) || !filepath.IsAbs(b) {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)

	return a == b || within(a, b) || within(b, a) || sameOrWithin(a, b) || sameOrWithin(b, a)
}

// sameOrWithin は、child かその親のどれかが、ファイルシステムの上で parent と同じディレクトリかを返す。
// 大文字と小文字を区別しないファイルシステム (NTFS、APFS の既定) や、シンボリックリンク、ジャンクションでは、
// 名前の違うパスが同じディレクトリを指すので、名前だけでは重なりを見逃す (#1097)。まだないディレクトリは、あるところまで遡って比較する。
// parent がなければ、名前で比較するほかないので、false を返す。
func sameOrWithin(child, parent string) bool {
	target, err := os.Stat(parent)
	if err != nil {
		return false
	}
	for dir := child; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, target) {
			return true
		}
		if filepath.Dir(dir) == dir {
			return false
		}
	}
}

// within は、Clean した絶対パスの child が、parent の中にあるかを返す。
func within(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)

	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func validateListen(addr string) error {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("must be in the form host:port: %w", err)
	}

	return nil
}

// poolIDPattern は、プール ID に使える文字。DB に記録し、環境変数でも渡すので、記号は - と _ に限る。
var poolIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// IsValidPoolID は、プール ID が使える文字だけでできているかどうかを返す。
// 録画設定でプールを指定するときも、同じ規則で検査する。
func IsValidPoolID(id string) bool {
	return poolIDPattern.MatchString(id)
}

func validatePool(id, mount string) error {
	if !IsValidPoolID(id) {
		return fmt.Errorf("pool ID %q must consist of lowercase letters, digits, - and _ (up to 63 characters)", id)
	}
	if !filepath.IsAbs(mount) {
		return fmt.Errorf("mount point of pool %q must be an absolute path", id)
	}

	return nil
}

func validateDatabaseURL(secret Secret) error {
	// url.Parse のエラーは URL の全文を含むので、秘密情報を漏らさないよう理由だけを返す。
	u, err := url.Parse(secret.Value())
	if err != nil {
		return errors.New("must be a valid URL")
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return errors.New("must use the postgres:// or postgresql:// scheme")
	}

	return nil
}

// ParseNetworks は、CIDR か IP アドレスの一覧を、ネットワークの一覧にする。IP アドレスは、そのアドレスだけのネットワークにする。
func ParseNetworks(networks []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(networks))
	for _, network := range networks {
		if prefix, err := netip.ParsePrefix(network); err == nil {
			prefixes = append(prefixes, prefix.Masked())

			continue
		}
		addr, err := netip.ParseAddr(network)
		if err != nil {
			return nil, fmt.Errorf("%q must be a CIDR or an IP address", network)
		}
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}

	return prefixes, nil
}

func validateNetworks(networks []string) error {
	_, err := ParseNetworks(networks)

	return err
}

// validateSecretHTTPURL は、秘密情報として扱う URL が、空でなければ http:// か https:// の URL であることを確認する。
func validateSecretHTTPURL(secret Secret) error {
	if secret.Value() == "" {
		return nil
	}

	// url.Parse のエラーは URL の全文を含むので、資格情報を漏らさないよう理由だけを返す。
	u, err := url.Parse(secret.Value())
	if err != nil {
		return errors.New("must be a valid URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http:// or https:// URL")
	}

	return nil
}

// validateHTTPURL は、空でなければ http:// か https:// の URL であることを確認する。
// validateMetrics は、OTLP でメトリクスを送る設定を確認する。
func (t *Telemetry) validateMetrics() []error {
	errs := []error{}
	if err := validateHTTPURL(t.OTLPMetricsEndpoint); err != nil {
		errs = append(errs, fieldError("telemetry.otlp_metrics_endpoint", err))
	}
	if t.OTLPMetricsProtocol != OTLPProtocolGRPC && t.OTLPMetricsProtocol != OTLPProtocolHTTP {
		errs = append(errs, fieldError("telemetry.otlp_metrics_protocol", fmt.Errorf("must be %s or %s", OTLPProtocolGRPC, OTLPProtocolHTTP)))
	}
	// 値は秘密情報なので、エラーには含めない。
	if _, err := t.OTLPMetricsHeaderMap(); err != nil {
		errs = append(errs, fieldError("telemetry.otlp_metrics_headers", errors.New("must be name=value pairs separated by commas")))
	}
	if t.OTLPMetricsIntervalSeconds <= 0 {
		errs = append(errs, fieldError("telemetry.otlp_metrics_interval_seconds", errors.New("must be positive")))
	}
	for _, pattern := range t.OTLPMetricsExclude {
		if _, err := path.Match(pattern, ""); err != nil {
			errs = append(errs, fieldError("telemetry.otlp_metrics_exclude", fmt.Errorf("%q is not a valid pattern", pattern)))
		}
	}

	return errs
}

func validateHTTPURL(endpoint string) error {
	if endpoint == "" {
		return nil
	}

	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("must be a valid URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http:// or https:// URL")
	}

	return nil
}

// Enabled は、OIDC でのログインを受け付けるかどうかを返す。
func (o *OIDC) Enabled() bool {
	return o.Issuer != ""
}

func (o *OIDC) validate() []error {
	errs := []error{}
	if !o.Enabled() {
		return errs
	}
	if err := validateHTTPURL(o.Issuer); err != nil {
		errs = append(errs, fieldError("auth.oidc.issuer", err))
	}
	if err := validateHTTPURL(o.RedirectURL); err != nil {
		errs = append(errs, fieldError("auth.oidc.redirect_url", err))
	}
	if o.ClientID == "" {
		errs = append(errs, fieldError("auth.oidc.client_id", errors.New("is required when auth.oidc.issuer is set")))
	}
	if !slices.Contains(o.Scopes, "openid") {
		errs = append(errs, fieldError("auth.oidc.scopes", errors.New("must include openid")))
	}
	if o.AutoCreate.Enabled {
		if o.UsernameClaim == "" {
			errs = append(errs, fieldError("auth.oidc.username_claim", errors.New("is required when auto_create is enabled")))
		}
		if o.AutoCreate.GroupsClaim == "" {
			errs = append(errs, fieldError("auth.oidc.auto_create.groups_claim", errors.New("is required when auto_create is enabled")))
		}
		if len(o.AutoCreate.AdminGroups)+len(o.AutoCreate.MemberGroups)+len(o.AutoCreate.ViewerGroups) == 0 {
			errs = append(errs, fieldError("auth.oidc.auto_create", errors.New("needs at least one of admin_groups, member_groups or viewer_groups")))
		}
	}

	return errs
}
