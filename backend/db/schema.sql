-- Kotatsu のスキーマの原本。変更したら mise run //backend:db:diff でマイグレーションを生成する。

-- このスキーマで動かしてよいバイナリの下限を、kotatsu migrate が記録する。
-- ローリング更新の間は新旧のバイナリが同時に動くので、DB のスキーマがバイナリより新しくても、
-- バイナリが知っている最新のマイグレーションがこの下限以上なら起動を許す。
CREATE TABLE schema_compatibility (
  -- 行を 1 つに限るためのカラム。
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  min_binary_version bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- リーダー選出に使うリース (設計書 1.4)。neko は名前 neko のリースを取ったインスタンスだけがアクティブになる。
-- 期限は各インスタンスの時計で決めるので、インスタンス間の時計のずれは NTP で抑えられている前提にする。
CREATE TABLE leases (
  name text PRIMARY KEY,
  -- リースを持っているインスタンスの ID。
  holder uuid NOT NULL,
  -- リースを取得し直すたびに増える世代番号。古いリーダーの書き込みを拒否するのに使う。
  generation bigint NOT NULL,
  acquired_at timestamptz NOT NULL,
  renewed_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);

-- 各ロールのインスタンスの登録簿 (設計書 1.4)。all では 1 つのプロセスがロールごとに 1 行ずつ書く。
CREATE TABLE instances (
  id uuid NOT NULL,
  role text NOT NULL,
  -- 他のインスタンスからこのインスタンスに届くアドレス (host:port)。
  address text NOT NULL,
  started_at timestamptz NOT NULL,
  heartbeat_at timestamptz NOT NULL,
  -- このインスタンスのバイナリが知っている、最新のマイグレーションのバージョン (#2195)。DB のスキーマで動かしてよい mikan が
  -- ほかにいるかを確認するのに使う。これを書く前のバイナリは NULL にする。
  schema_version bigint,
  -- 録画できずに担当を手放した mikan が、担当を取らずにいる期限 (#2200)。ほかの mikan が、担当を任せる先に数えないのに使う。
  acquire_paused_until timestamptz,
  PRIMARY KEY (id, role)
);

CREATE INDEX instances_role_heartbeat_at_idx ON instances (role, heartbeat_at);

-- 変更通知のチャンネルごとのバージョン (設計書 1.4)。変更を書くトランザクションの中でバージョンを上げ、NOTIFY も送る。
-- LISTEN を使えないときは、バージョンをポーリングして変更を知る。
CREATE TABLE change_versions (
  channel text PRIMARY KEY,
  version bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 監査ログ (設計書 8.5)。誰が何をしたかを記録する。
CREATE TABLE audit_events (
  id uuid PRIMARY KEY,
  occurred_at timestamptz NOT NULL,
  -- 操作者の種類。user ならユーザーの操作、system ならシステムのロールの操作。
  actor_type text NOT NULL,
  -- 操作したユーザーの ID。ユーザーを消しても記録は残すので、users への外部キーは張らない。
  actor_user_id uuid,
  -- 操作したシステムのロールの名前 (neko など)。
  actor_role text,
  -- 操作の種類 (rule.create など)。
  action text NOT NULL,
  -- 対象の種類と ID。ID の形は対象ごとに異なるので文字列で持つ。
  target_type text NOT NULL,
  target_id text,
  -- 変更の要約。
  summary jsonb NOT NULL,
  -- 送信元。システムの操作では空。
  source_ip inet,
  user_agent text,
  -- MCP のクライアントを経由した操作では、クライアントの ID (クライアントのメタデータの URL。#964)。
  actor_client text,
  CONSTRAINT audit_events_actor_check CHECK (
    (actor_type = 'user' AND actor_user_id IS NOT NULL AND actor_role IS NULL)
    OR (actor_type = 'system' AND actor_user_id IS NULL AND actor_role IS NOT NULL)
  )
);

-- 保持期間を過ぎた記録を消すときと、新しい順に並べるときに使う。
CREATE INDEX audit_events_occurred_at_idx ON audit_events (occurred_at);

-- ユーザー (設計書 9.7)。ロールは admin (管理者)、member (メンバー)、viewer (視聴者) のどれか。
CREATE TABLE users (
  id uuid PRIMARY KEY,
  username text NOT NULL,
  display_name text NOT NULL,
  role text NOT NULL CHECK (role IN ('admin', 'member', 'viewer')),
  -- パスワードのハッシュ (設計書 9.3)。OIDC だけでログインするユーザーでは空。
  password_hash text,
  -- 無効にした日時。無効にしたユーザーのセッションは使えない。
  disabled_at timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- ユーザー名は大文字と小文字を区別せずに一意にする。citext は拡張を要するので使わない。
CREATE UNIQUE INDEX users_lower_username_idx ON users (lower(username));

-- 読み取り専用の API トークン (#431、設計書 9.8)。EPGStation 互換の読み取り API (/api/*) を、外のクライアントから使うのに発行する。
-- トークンは発行したときにだけ見せ、DB には SHA-256 だけを保存する。トークンは、発行したユーザーのロールのまま動く。
CREATE TABLE api_tokens (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- name は、どのクライアントに渡したかを見分けるための名前。1〜64 文字。
  name text NOT NULL,
  token_hash bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL,
  -- 最後に使われた日時。書き込みを減らすため、一定の間隔でしか更新しない。使われていなければ NULL。
  last_used_at timestamptz
);

CREATE INDEX api_tokens_user_id_idx ON api_tokens (user_id);

-- 発行した外部プレイヤー用の署名付き URL (#1757、設計書 7.6、9.6)。管理者が一覧して、1 本ずつ取り消せるようにする。
-- URL の署名には id を含め、行がなくなった (取り消した) URL は、期限の前でも拒否する。期限の過ぎた行は、次に発行するときに消す。
CREATE TABLE stream_urls (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- resource は、署名したパス (/api/streams/services/... か /api/streams/recordings/...)。
  resource text NOT NULL,
  -- target_name は、一覧に出す、発行したときのサービス名か録画の名前。
  target_name text NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL,
  -- 最後に開かれた日時。書き込みを減らすため、一定の間隔でしか更新しない。開かれていなければ NULL。
  last_used_at timestamptz
);

CREATE INDEX stream_urls_expires_at_idx ON stream_urls (expires_at);

-- calendar_feeds は、Cookie を送れないアプリに配信する URL の秘密の値 (設計書 9.8)。ユーザーと種類ごとに 1 つだけ持つ。
-- 種類は、予約の iCalendar (calendar。#1255) と、ライブ視聴の M3U と番組表の XMLTV (iptv。#1324)。用途ごとに別の値にし、別々に取り消せる。
-- 秘密の値そのものは持たず、SHA-256 だけを持つ。発行し直すと、前の URL は使えなくなる。
CREATE TABLE calendar_feeds (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind text NOT NULL DEFAULT 'calendar' CHECK (kind IN ('calendar', 'iptv')),
  token_hash bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL,
  -- 最後に読まれた日時。書き込みを減らすため、一定の間隔でしか更新しない。読まれていなければ NULL。
  last_used_at timestamptz,
  PRIMARY KEY (user_id, kind)
);

-- MCP のクライアントの認可コード (#963、設計書 9.9)。同意したときに作り、トークンと引き換えたら消す。
-- 認可コードそのものは持たず、SHA-256 だけを保存する。
CREATE TABLE oauth_authorization_codes (
  code_hash bytea PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- client_id は、クライアントのメタデータの URL (CIMD)。client_name は、同意したときのクライアントの名前。
  client_id text NOT NULL,
  client_name text NOT NULL,
  redirect_uri text NOT NULL,
  -- code_challenge は、PKCE の S256 の値。
  code_challenge text NOT NULL,
  scopes text[] NOT NULL,
  -- resource は、トークンを使ってよい MCP サーバーの URL (RFC 8707)。
  resource text NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);

-- MCP のクライアントとの連携 (#963、設計書 9.9)。認可コードをトークンと引き換えたときに作り、
-- そこから入れ替えていくトークンの系統をまとめる。取り消すと行を消し、系統のトークンもまとめて消える。
CREATE TABLE oauth_grants (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  client_id text NOT NULL,
  client_name text NOT NULL,
  scopes text[] NOT NULL,
  resource text NOT NULL,
  created_at timestamptz NOT NULL,
  -- 最後にアクセストークンを使った日時。書き込みを減らすため、一定の間隔でしか更新しない。使われていなければ NULL。
  last_used_at timestamptz
);

CREATE INDEX oauth_grants_user_id_idx ON oauth_grants (user_id);

-- MCP のクライアントに発行したアクセストークンとリフレッシュトークン (#963、設計書 9.9)。SHA-256 だけを保存する。
CREATE TABLE oauth_tokens (
  token_hash bytea PRIMARY KEY,
  grant_id uuid NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('access', 'refresh')),
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL,
  -- used_at は、リフレッシュトークンを使って入れ替えた日時。使い済みのものがもう一度来たら、盗まれたとみなして系統ごと取り消す。
  used_at timestamptz,
  CHECK (kind = 'refresh' OR used_at IS NULL)
);

CREATE INDEX oauth_tokens_grant_id_idx ON oauth_tokens (grant_id);
CREATE INDEX oauth_tokens_expires_at_idx ON oauth_tokens (expires_at);

-- サーバー側で持つセッション (設計書 9.5)。全インスタンスで共有する。
-- Cookie にはランダムなトークンを入れ、DB にはその SHA-256 だけを保存する。DB が漏れても、セッションを乗っ取れない。
CREATE TABLE sessions (
  id uuid PRIMARY KEY,
  token_hash bytea NOT NULL UNIQUE,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL,
  -- 最後にパスワードなどで認証した日時。重要な操作の前の再認証 (設計書 9.5) の判定に使う。
  authenticated_at timestamptz NOT NULL,
  -- 最後に使われた日時。無操作の期限の判定に使う。書き込みを減らすため、一定の間隔でしか更新しない。
  last_seen_at timestamptz NOT NULL,
  -- 絶対的な期限。使われ続けていても、これを過ぎたら使えない。
  expires_at timestamptz NOT NULL,
  -- ユーザーが失効させた日時。
  revoked_at timestamptz,
  -- セッションの一覧で、どの端末かを見分けるための情報。
  user_agent text NOT NULL,
  source_ip inet
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- 初回セットアップのトークン (設計書 9.2)。管理者が 1 人もいない間だけ発行し、管理者を作ったら消す。
-- トークンそのものは保存せず、SHA-256 だけを保存する。
CREATE TABLE setup_tokens (
  token_hash bytea PRIMARY KEY,
  created_at timestamptz NOT NULL
);

-- パスワードの確認を終え、第二要素の確認を待っているログイン (設計書 9.3)。
-- パスワードでのログインは、第二要素を確認するまでセッションにしない。
-- Cookie にはランダムなトークンを入れ、DB にはその SHA-256 だけを保存する。
CREATE TABLE login_challenges (
  id uuid PRIMARY KEY,
  token_hash bytea NOT NULL UNIQUE,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL,
  -- 第二要素の確認に失敗した回数。上限に達したら、パスワードの確認からやり直させる。
  failed_attempts integer NOT NULL DEFAULT 0,
  -- 第二要素としてパスキーを確認する手続きの途中の状態 (go-webauthn の SessionData)。始めていなければ空。
  webauthn_session jsonb,
  user_agent text NOT NULL,
  source_ip inet
);

CREATE INDEX login_challenges_user_id_idx ON login_challenges (user_id);

-- 第二要素の TOTP (設計書 9.3)。ユーザーごとに 1 つだけ持つ。
-- 秘密キーは、アプリの秘密キーで暗号化して保存する (設計書 8.4)。
CREATE TABLE user_totps (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  secret_encrypted bytea NOT NULL,
  -- 最後に受け付けたコードのステップ。同じコードを使い回させないため、これ以下のステップは受け付けない。
  last_used_step bigint NOT NULL,
  created_at timestamptz NOT NULL
);

-- 登録中の TOTP。認証アプリに秘密キーを読ませ、コードで確認するまでの間だけ持つ。
CREATE TABLE totp_enrollments (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  secret_encrypted bytea NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);

-- リカバリーコード (設計書 9.3)。どれも 1 回だけ使える。
-- コードは 50 ビットのランダムな値なので、パスワードと違い、SHA-256 のハッシュで足りる。
CREATE TABLE user_recovery_codes (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  code_hash bytea NOT NULL,
  created_at timestamptz NOT NULL,
  used_at timestamptz,
  UNIQUE (user_id, code_hash)
);

-- OIDC の IdP のユーザーとの紐付け (設計書 9.4)。ユーザーは (issuer, subject) の組で特定する。
CREATE TABLE user_oidc_identities (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  issuer text NOT NULL,
  subject text NOT NULL,
  -- ID トークンの picture のクレーム (#778)。ログインするたびに書き直す。なければ NULL。
  -- 画像は、ブラウザに IdP から読ませず、tenban がプロキシする (/media/users/{id}/avatar)。
  picture text,
  created_at timestamptz NOT NULL,
  last_used_at timestamptz,
  UNIQUE (issuer, subject)
);

CREATE INDEX user_oidc_identities_user_id_idx ON user_oidc_identities (user_id);

-- OIDC でのログインの途中の状態。IdP から戻ってくるまでの間だけ持ち、Cookie に入れたトークンで検索する。
-- PKCE の code_verifier はサーバーにだけ置くので、暗号化しない。
CREATE TABLE oidc_logins (
  id uuid PRIMARY KEY,
  token_hash bytea NOT NULL UNIQUE,
  state text NOT NULL,
  nonce text NOT NULL,
  code_verifier text NOT NULL,
  -- IdP に渡したリダイレクト URI。トークンと引き換えるときに、同じ値を渡す。
  redirect_uri text NOT NULL,
  -- IdP での再認証 (設計書 9.5) なら、認証の日時を更新するセッション。紐付けなら、始めたセッション。ログインなら NULL。
  session_id uuid REFERENCES sessions (id) ON DELETE CASCADE,
  -- 再認証か紐付けを終えたときに戻す、画面のパス。ログインなら NULL。
  return_to text,
  -- ログイン中のユーザーを IdP のユーザーと紐付ける (設計書 9.4) なら true。session_id も、紐付けを始めたセッションにする。
  link boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);

CREATE INDEX oidc_logins_expires_at_idx ON oidc_logins (expires_at);

-- パスキー (設計書 9.3)。第二要素にも、単体でのログインにも使う。
CREATE TABLE user_passkeys (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- オーセンティケーターが決めたクレデンシャルの ID。ログインのときに、これでパスキーを検索する。
  credential_id bytea NOT NULL UNIQUE,
  -- go-webauthn の Credential を JSON にしたもの。公開鍵、署名の回数、フラグを持つ。
  credential jsonb NOT NULL,
  -- 登録したときの RP ID (接続したホスト名)。パスキーは、このホスト名でしか使えない。
  rp_id text NOT NULL,
  name text NOT NULL,
  created_at timestamptz NOT NULL,
  last_used_at timestamptz
);

CREATE INDEX user_passkeys_user_id_idx ON user_passkeys (user_id);

-- パスキーの登録、パスキーだけでのログイン、パスキーでの再認証の手続きの途中の状態。Cookie に入れたトークンで検索する。
-- パスワードの後の第二要素としての手続きは、login_challenges の webauthn_session に持つ。
CREATE TABLE webauthn_ceremonies (
  id uuid PRIMARY KEY,
  token_hash bytea NOT NULL UNIQUE,
  kind text NOT NULL CHECK (kind IN ('registration', 'login', 'reauthentication')),
  -- 登録や再認証をするユーザー。ログインでは、どのユーザーかをオーセンティケーターが答えるまで分からないので空。
  user_id uuid REFERENCES users (id) ON DELETE CASCADE,
  -- go-webauthn の SessionData を JSON にしたもの。チャレンジを持つ。
  session jsonb NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);

CREATE INDEX webauthn_ceremonies_expires_at_idx ON webauthn_ceremonies (expires_at);

-- ログインの試行回数の制限 (設計書 9.5)。アカウント単位と IP 単位の 2 種類の行を持つ。
-- 失敗が続くと待ち時間を指数的に延ばすが、上限を設けて永久にはロックしない。
CREATE TABLE login_throttles (
  -- 制限の単位。account:<小文字のユーザー名> か ip:<アドレス>。存在しないユーザー名も制限する。
  key text PRIMARY KEY,
  -- 連続した失敗の回数。成功するか、最後の失敗から十分に時間が経つと数え直す。
  failures integer NOT NULL,
  -- この時刻までは、試行を受け付けない。
  locked_until timestamptz NOT NULL,
  last_failed_at timestamptz NOT NULL
);

-- 画面から変える、全体の設定 (設計書 11.2)。1 行だけ持つ。行がなければ、既定値を使う。
CREATE TABLE system_settings (
  id smallint PRIMARY KEY CHECK (id = 1),
  -- 録画設定の全体の既定値 (設計書 4.7)。ルールの上書きと同じ形で、Go の既定値に重ねる。
  -- 新しい項目を足しても、古い行は Go の既定値のまま読める。
  recording_defaults jsonb NOT NULL,
  -- 過去の番組の保持期間 (日)。0 なら無期限 (設計書 3.4)。
  archive_retention_days integer NOT NULL CHECK (archive_retention_days >= 0),
  -- 配信し終えた通知の保持期間 (日)。既読か未読かにかかわらず、これより古い通知を消す。0 なら無期限 (#551)。
  notification_retention_days integer NOT NULL DEFAULT 90 CHECK (notification_retention_days >= 0),
  -- 録画の再生位置の保持期間 (日)。最後に更新してからこれより経った再生位置を消す。0 なら無期限 (#1366)。
  watch_progress_retention_days integer NOT NULL DEFAULT 365 CHECK (watch_progress_retention_days >= 0),
  -- 外部との通信を記録するかどうか (#1369)。既定では記録しない。
  network_activity_enabled boolean NOT NULL DEFAULT false,
  -- 外部との通信の記録を有効にした日時。無効の間は NULL。
  network_activity_enabled_at timestamptz,
  -- 外部との通信の記録の保持期間 (日)。
  network_activity_retention_days integer NOT NULL DEFAULT 30 CHECK (network_activity_retention_days >= 1),
  -- MCP のクライアントに、認可サーバーと MCP サーバーを使わせるかどうか (#963)。既定では使わせない。
  mcp_enabled boolean NOT NULL DEFAULT false,
  -- データ放送の文書の双方向の通信を、tenban がプロキシするかどうか (#501)。既定ではプロキシしない。
  data_broadcast_ip_enabled boolean NOT NULL DEFAULT false,
  -- 外部プレイヤー用の署名付き URL を発行し、受け付けるかどうか (#1755、設計書 7.6)。既定では発行しない。
  external_player_urls_enabled boolean NOT NULL DEFAULT false,
  -- IPTV のクライアント用の URL を発行し、受け付けるかどうか (#1755、設計書 9.8)。既定では発行しない。
  iptv_feeds_enabled boolean NOT NULL DEFAULT false,
  -- 録画の詳細の「ダウンロード」で、録画を 1 本のファイルとして保存させるかどうか (#1762、設計書 7.6)。既定では保存させない。
  recording_downloads_enabled boolean NOT NULL DEFAULT false,
  -- CM の区間の見分け方 (#1505、設計書 6.1)。ffmpeg は無音とシーンの切り替わり、logo は局ロゴ (高精度だが、時間と CPU を多く使う)。既定は ffmpeg。
  cm_detector text NOT NULL DEFAULT 'ffmpeg',
  -- CM の区間を見分け終えたら、TS のセグメントの隣の chapters フォルダーに、TvtPlay のチャプターのファイルを書くかどうか (#1737、設計書 6.1)。
  -- 保存先にファイルを足すので、既定では書かない。
  tvtplay_chapters_enabled boolean NOT NULL DEFAULT false,
  -- EPGStation 互換の API (/api/epgstation/*) を提供し、API トークンを発行させるかどうか (#1769、設計書 9.8)。既定では提供しない。
  epgstation_api_enabled boolean NOT NULL DEFAULT false,
  -- しょぼいカレンダー、Annict、AniList との連携 (アニメの番組と作品の結びつき) を使うかどうか (設計書 3.8)。
  -- 外部へ問い合わせるので、既定では使わない (設計書 0.3)。
  anime_linking_enabled boolean NOT NULL DEFAULT false,
  -- TMDB との連携 (ドラマの番組と作品の結びつき) を使うかどうか (#1651、設計書 3.9)。
  -- 外部へ問い合わせるので、既定では使わない (設計書 0.3)。
  drama_linking_enabled boolean NOT NULL DEFAULT false,
  -- 管理者がオプトインした実況のコメントのソース (#1405、設計書 7.4)。外部へ問い合わせるので、既定では空にする (設計書 0.3)。
  comment_sources text[] NOT NULL DEFAULT '{}',
  -- ルールを作るときの既定値 (重複の回避と期間、イベントリレーへの追従、同じエピソードをまとめるか。#470、#1498)。変えた項目だけを持ち、Go の既定値に重ねる。
  rule_defaults jsonb NOT NULL DEFAULT '{}',
  -- 字幕の外字 (DRCS) を文字に置き換えるテーブル (#825)。{"外字の画像の MD5 (小文字の 16 進)": "文字"} の形。
  drcs_replacements jsonb NOT NULL DEFAULT '{}',
  -- ライブ視聴しているサービスを、視聴している間だけタイムシフトで録るかどうか (設計書 5.7、#1408)。ディスクを使うので、既定では録らない。
  timeshift_while_watching boolean NOT NULL DEFAULT false,
  -- 視聴している間だけ録るサービスの保持時間 (秒)。範囲は timeshift_channels の保持時間と同じ。
  timeshift_while_watching_retention_seconds integer NOT NULL DEFAULT 3600 CHECK (timeshift_while_watching_retention_seconds BETWEEN 600 AND 86400),
  -- 重複の回避で「録画済み」とみなす、判定対象のドロップ (映像と音声の PID のもの) の数の上限 (設計書 4.4、付録 A)。
  -- 0 なら、映像か音声に 1 件でもドロップのある録画は録画済みとみなさず、再放送で録り直す。
  history_max_drops integer NOT NULL DEFAULT 0 CHECK (history_max_drops BETWEEN 0 AND 1000),
  -- 監査ログの保持期間 (日。設計書 8.5)。これを過ぎた記録は、nekonote が 1 日ごとに消す (#1869 で設定ファイルから移した)。
  audit_retention_days integer NOT NULL DEFAULT 365 CHECK (audit_retention_days BETWEEN 1 AND 3650),
  -- 監査ログの送信元の IP アドレスと User-Agent の保持期間 (日。#1367)。過ぎた記録は、この 2 つだけを空にする。
  audit_client_info_retention_days integer NOT NULL DEFAULT 90 CHECK (audit_client_info_retention_days BETWEEN 1 AND 3650),
  -- パスワードを設定するときに、Have I Been Pwned に漏洩済みかを照会するかどうか (設計書 9.3)。外部へ問い合わせるので、既定では照会しない。
  hibp_enabled boolean NOT NULL DEFAULT false,
  -- Web Push で、プッシュサービスに示す送り手の連絡先 (mailto: か https: の URI。RFC 8292、設計書 6.2)。空なら Kotatsu のリポジトリの URL にする。
  web_push_subject text NOT NULL DEFAULT '' CHECK (web_push_subject = '' OR web_push_subject LIKE 'mailto:%' OR web_push_subject LIKE 'https://%'),
  -- 録画のシークバー用のプレビュー画像を作るかどうか (設計書 6.1)。低スペック機では切って、代表画像だけにして負荷を減らせる。
  thumbnail_previews_enabled boolean NOT NULL DEFAULT true,
  -- all の構成を Windows か macOS で動かすときに、OS のスリープを扱うかどうか (#1522、設計書 11.7)。Linux とコンテナでは何もしない。
  sleep_control_enabled boolean NOT NULL DEFAULT true,
  -- 字幕の自動生成で whisper-cli に使わせるスレッドの数 (#1682)。0 なら、nekonote の CPU の数の半分 (1〜8) にする。
  caption_threads integer NOT NULL DEFAULT 0 CHECK (caption_threads BETWEEN 0 AND 256),
  -- 同梱した対応表に重ねる、サービスとニコニコ実況のチャンネルの対応 (設計書 7.4、#1869)。{"ネットワーク ID:サービス ID": "jk1"} の形。
  jikkyo_channels jsonb NOT NULL DEFAULT '{}',
  -- 後処理のジョブを始めてよい時間帯 (設計書 6.1、#2613)。{"transcode": {"start": 1320, "end": 360}} の形で、分は表示のタイムゾーンの 0 時から。
  -- 書いていない種類は、いつでも始める。
  post_processing_windows jsonb NOT NULL DEFAULT '{}',
  -- キャプチャを残した後に、データディレクトリに残す空き容量 (バイト。設計書 7.5、#2826)。これを下回るなら、キャプチャを残さない。0 なら確認しない。
  capture_min_free_bytes bigint NOT NULL DEFAULT 1000000000 CHECK (capture_min_free_bytes >= 0),
  updated_at timestamptz NOT NULL
);

-- 通知するイベント (設計書 6.2)。各ロールが、出来事を書くトランザクションの中で記録する。
-- nekonote の配信のジョブが、ユーザーごとの通知に配信し、配信した日時を記録する。
CREATE TABLE notification_events (
  id uuid PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN (
    'recording_started', 'recording_completed', 'recording_stopped', 'recording_failed',
    'reservation_conflict', 'storage_low', 'tuner_server_unreachable',
    'watch_reminder', 'caption_keyword_found', 'anime_recorded', 'anime_record_failed', 'drama_recorded', 'drama_record_failed', 'scrambled_recordings',
    'lineup_changed'
  )),
  occurred_at timestamptz NOT NULL,
  -- 画面に出す文の材料 (番組名や理由など)。種類ごとに項目が違う。
  payload jsonb NOT NULL,
  -- ユーザーごとの通知に配信した日時。まだ配信していなければ NULL。
  dispatched_at timestamptz,
  -- 受け取るユーザー。NULL なら、有効なユーザー全員に届ける。手動予約の録画は、予約したユーザーだけに届ける (設計書 6.2)。
  audience uuid[],
  -- ルール予約の録画の通知かどうか。ルール予約の録画の通知を受け取らない設定のユーザーには届けない。
  by_rule boolean NOT NULL DEFAULT false
);

-- 配信していないイベントを、古い順に取得するのに使う。
CREATE INDEX notification_events_pending_idx ON notification_events (occurred_at) WHERE dispatched_at IS NULL;

-- 配信し終えたイベントを、保持期間を過ぎたものから消すのに使う (#551)。
CREATE INDEX notification_events_dispatched_idx ON notification_events (occurred_at) WHERE dispatched_at IS NOT NULL;

-- 字幕キーワードの通知を、同じ放送で既に通知したかを確認するときと、字幕キーワードと一緒に消すときに引く (設計書 6.6)。
CREATE INDEX notification_events_caption_keyword_idx ON notification_events ((payload->>'keywordId')) WHERE kind = 'caption_keyword_found';

-- 画面内の通知 (設計書 6.2)。既読はユーザーごとに管理する。
CREATE TABLE notifications (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  event_id uuid NOT NULL REFERENCES notification_events (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL,
  read_at timestamptz,
  UNIQUE (user_id, event_id)
);

CREATE INDEX notifications_user_id_created_at_idx ON notifications (user_id, created_at DESC, id DESC);

-- 通知のイベントを消すと、ユーザーごとの通知も消える (ON DELETE CASCADE)。そのときにイベントで検索する (#551)。
CREATE INDEX notifications_event_id_idx ON notifications (event_id);

-- イベントの種類ごとの通知設定 (設計書 6.2)。行がなければ、どの通知先でも受け取る。
CREATE TABLE notification_preferences (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN (
    'recording_started', 'recording_completed', 'recording_stopped', 'recording_failed',
    'reservation_conflict', 'storage_low', 'tuner_server_unreachable',
    'watch_reminder', 'caption_keyword_found', 'anime_recorded', 'anime_record_failed', 'drama_recorded', 'drama_record_failed', 'scrambled_recordings',
    'lineup_changed'
  )),
  -- 画面内の通知で受け取るかどうか。
  in_app boolean NOT NULL,
  -- Web Push で受け取るかどうか。購読していなければ届かない。
  web_push boolean NOT NULL,
  -- ルール予約の通知も受け取るかどうか。録画の通知と競合の通知でだけ使う。
  rule_reservations boolean NOT NULL DEFAULT true,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, kind)
);

-- ユーザーの設定のバージョン (設計書 9.1)。ユーザーが自分の設定を変えるたびに上げ、同じユーザーのほかの端末に、subscription で通知する。
CREATE TABLE user_setting_versions (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  version bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 再生中のプレイヤー (#459、設計書 7.7)。プレイヤーを開いた端末が登録し、状態を送り続ける。
-- 同じユーザーのほかの端末は、一覧から選んで操作する。last_seen_at が古いものは、閉じたとみなす。
-- セッションを消すと、そのセッションで開いたプレイヤーも消す。端末の名前は、セッションの User-Agent から作る。
CREATE TABLE players (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
  -- 再生の状態 (何を見ているか、再生位置、音量など)。GraphQL の PlayerStateInput をそのまま入れる。
  state jsonb NOT NULL,
  started_at timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL,
  -- 画面が登録ごとに作る値 (#2332)。登録をやり直したときに、同じセッションの同じ値なら、先に登録したプレイヤーを返す。
  register_key text
);

CREATE INDEX players_user_id_idx ON players (user_id, last_seen_at);
CREATE UNIQUE INDEX players_session_id_register_key_idx ON players (session_id, register_key);

-- プレイヤーへの操作 (#459)。操作される端末は、届いた順に、前に読んだものより新しい操作を読む。古い操作は、送るときに消す。
CREATE TABLE player_commands (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  player_id uuid NOT NULL REFERENCES players (id) ON DELETE CASCADE,
  command jsonb NOT NULL,
  created_at timestamptz NOT NULL
);

CREATE INDEX player_commands_player_id_idx ON player_commands (player_id, id);

-- ユーザーごとの、再生中のプレイヤーの一覧のバージョン。登録、取り消し、通知するべき状態の変化で上げる。
-- user_setting_versions と分けるのは、再生の状態が変わるたびに、設定の画面を読み直させないため。
CREATE TABLE player_versions (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  version bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 端末をまたいで同期する、プレイヤーの設定 (設計書 9.1)。行がなければ既定値を使う。
CREATE TABLE user_settings (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  -- ユーザーがオプトインした実況のコメントのソース (#1405)。全体の設定でも有効なソースだけを使う。
  comment_sources text[] NOT NULL DEFAULT '{}',
  -- 字幕と文字スーパーを出すかどうか。
  captions_enabled boolean NOT NULL DEFAULT true,
  -- 視聴予約の通知を、放送の何分前に送るか (設計書 4.8)。
  watch_reminder_minutes integer NOT NULL DEFAULT 5 CHECK (watch_reminder_minutes BETWEEN 0 AND 60),
  -- 実況のコメントの表示とミュートの設定 (#488)。{opacity, speed, scale, showAll, mutedKeywords, mutedUsers, mutedCommands} の形。NULL なら既定値。
  comment_settings jsonb,
  -- 字幕の見た目と、文字スーパーを出すかどうかの設定 (#491)。{superimposeLive, superimposeRecorded, stroke, backgroundOpacity} の形。NULL なら既定値。
  caption_settings jsonb,
  -- 画面が端末に保存していた設定のうち、端末をまたいで同期するもの (#1862)。画面の保存先のキーから、保存した文字列への対応。
  -- 値の内容は画面が決め、サーバーは許したキーと長さだけを確認する。
  preferences jsonb NOT NULL DEFAULT '{}',
  updated_at timestamptz NOT NULL
);

-- Web Push の購読 (設計書 6.2)。ブラウザの PushSubscription を、ユーザーごとに持つ。
CREATE TABLE web_push_subscriptions (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- プッシュサービスの送り先の URL。端末とブラウザごとに 1 つ決まる。
  endpoint text NOT NULL UNIQUE,
  -- 通知を暗号化する、ブラウザの P-256 の公開鍵 (非圧縮の 65 バイト) と、認証用の秘密 (16 バイト) (RFC 8291)。
  p256dh bytea NOT NULL,
  auth bytea NOT NULL,
  -- 購読した端末を、ユーザーが見分けるための User-Agent。
  user_agent text NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  -- 購読したセッション。セッションを失効させたら、この購読も消す (#1365)。セッションの行が消えても、購読は残す。
  session_id uuid REFERENCES sessions (id) ON DELETE SET NULL
);

CREATE INDEX web_push_subscriptions_user_id_idx ON web_push_subscriptions (user_id);
CREATE INDEX web_push_subscriptions_session_id_idx ON web_push_subscriptions (session_id);

-- Web Push の送り手を示す VAPID のキー (設計書 6.2、RFC 8292)。行は 1 つだけ持ち、初めて使うときに作る。
CREATE TABLE vapid_keys (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  -- P-256 の公開鍵 (非圧縮の 65 バイト)。ブラウザが購読するときの applicationServerKey に渡す。
  public_key bytea NOT NULL,
  -- 秘密鍵。アプリの秘密キーで暗号化する (設計書 8.4)。
  private_key_ciphertext bytea NOT NULL,
  created_at timestamptz NOT NULL
);

-- 管理者が設定する Webhook (設計書 6.2)。通知するイベントを、外部のサービスに送る。
CREATE TABLE webhooks (
  id uuid PRIMARY KEY,
  name text NOT NULL,
  url text NOT NULL,
  -- 送る形式。汎用の JSON、Discord、Slack のいずれか。
  format text NOT NULL CHECK (format IN ('json', 'discord', 'slack')),
  -- 送るイベントの種類。
  kinds text[] NOT NULL,
  -- 署名用の秘密キー。アプリの秘密キーで暗号化する (設計書 8.4)。
  secret_ciphertext bytea NOT NULL,
  enabled boolean NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- チャンネル種別 (設計書 3.1)。チューナーサーバーが返す文字列をそのまま主キーにする。
-- GR、BS、CS、SKY には表示名と並び順の既定値を持たせ、それ以外の種別は、同期で見つけたときに種別の文字列のまま足す。
-- 管理者は表示名、並び順、使うかどうかを画面から変えられるので、同期は既にある行を上書きしない。
CREATE TABLE channel_types (
  type text PRIMARY KEY,
  display_name text NOT NULL,
  sort_order integer NOT NULL,
  -- 使う放送波かどうか。管理者が無効にした放送波のサービスは、非表示のサービスと同じく番組表、ライブ、外部向けの API に出さず、
  -- 放送波の一覧と番組検索からも外す。EPG の同期と、ルールの照合、予約、録画は続ける (設計書 3.1)。
  enabled boolean NOT NULL DEFAULT true
);

-- サービス (設計書 3.2)。Mirakurun のサービス ID (networkId × 100000 + serviceId) を主キーにする。
-- 上流の整数は Go の int で受け取るので、変換で桁あふれを考えずに済むよう、整数のカラムは bigint にそろえる。
-- 上流から消えたサービスも、予約や録画から参照されうるので消さない。
CREATE TABLE services (
  id bigint PRIMARY KEY,
  network_id bigint NOT NULL,
  -- 放送のサービス ID (Mirakurun の serviceId)。主キーの id と区別するため sid と呼ぶ。
  sid bigint NOT NULL,
  name text NOT NULL,
  -- NFKC で正規化した名前 (設計書 3.5)。Mirakurun はサービス名を全角で返す。
  name_normalized text NOT NULL,
  service_type bigint NOT NULL,
  channel_type text NOT NULL REFERENCES channel_types (type),
  channel text NOT NULL,
  remote_control_key_id bigint,
  logo_id bigint,
  -- 番組表に出さないマークと、並び順の上書き。どちらも管理者が画面から変え、同期は上書きしない。
  hidden boolean NOT NULL DEFAULT false,
  sort_order integer,
  -- 上流 (チューナーサーバー) のサービスの一覧に、無いと初めて気づいた時刻 (#1973)。上流に戻ったら NULL に戻す。
  -- 予約や録画から参照されうるので行は消さず、無いまま 24 時間たったら、番組表や選択肢から外す (domain.ServiceGoneAfter)。
  gone_at timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 放送の NIT[actual] で読んだ、衛星のネットワークの構成 (#1519)。録画とタイムシフトの TS から mikan が書き、
-- neko が、チューナーサーバーのサービスの一覧と比較する。ネットワークごとに、最後に読んだものだけを持つ。
CREATE TABLE broadcast_lineups (
  network_id integer PRIMARY KEY,
  version smallint NOT NULL,
  -- トランスポートストリームごとの、周波数 (kHz) と、サービスリスト記述子のサービス (lineup.Stream の JSON の配列)。
  streams jsonb NOT NULL,
  observed_at timestamptz NOT NULL
);

-- 放送の EIT[p/f] (自 TS) で読んだ、衛星のサービスの番組の有無 (#2034)。録画とタイムシフトの TS から mikan が書き、
-- neko が、NIT に載っていても番組のないサービスを、新しい局と数えないのに使う。サービスごとに、最後に読んだものだけを持つ。
CREATE TABLE broadcast_service_activities (
  network_id integer NOT NULL,
  service_id integer NOT NULL,
  transport_stream_id integer NOT NULL,
  -- has_events は、放送中か次の番組のどちらかが載っていたかどうか。両方のセクションを読んでから書く。
  has_events boolean NOT NULL,
  observed_at timestamptz NOT NULL,
  PRIMARY KEY (network_id, service_id)
);

-- 放送の SDT[actual] で読んだ、地上波のネットワークのテレビのサービス (#1519)。録画とタイムシフトの TS から mikan が書き、
-- neko が、チューナーサーバーのサービスの一覧と比較する。ネットワークごとに、最後に読んだものだけを持つ。
CREATE TABLE terrestrial_lineups (
  network_id integer PRIMARY KEY,
  transport_stream_id integer NOT NULL,
  version smallint NOT NULL,
  -- サービス記述子のあるサービスの、service_id と service_type (lineup.Service の JSON の配列)。
  services jsonb NOT NULL,
  observed_at timestamptz NOT NULL
);

-- 録画している TS の CDT から集めた、サービスのロゴ (#1308、設計書 3.1)。チューナーサーバーがロゴを返さないときに返す。
-- ロゴはネットワークごとの logo_id で送られ、サービスとは services.logo_id で結ぶ。サービスより先に届くこともあるので、外部キーは張らない。
CREATE TABLE service_logos (
  network_id bigint NOT NULL,
  logo_id bigint NOT NULL,
  -- ロゴの種類 (logo_type)。大きさを表す (ARIB TR-B15)。
  logo_type smallint NOT NULL,
  version bigint NOT NULL,
  -- パレットを補った PNG。
  data bytea NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (network_id, logo_id, logo_type)
);

-- 放送中の番組と、これから放送される番組 (設計書 3.4)。
-- Mirakurun と同じく、サービスと eventId の組で一意にする。EID は再利用されうるが、上流が同時に持つ番組の中では一意である。
-- 放送時間が変わっても同じ行を更新するので、番組予約は (サービス, eventId) で番組を追える (設計書 4.6)。
-- 開始時刻で番組を見分けるのは、放送が終わった番組を program_archives へ移すときである。
CREATE TABLE programs (
  service_id bigint NOT NULL REFERENCES services (id),
  event_id bigint NOT NULL,
  -- Mirakurun の番組 ID。属性として持つだけで、番組の同一性の判定には使わない (設計書 3.2)。
  mirakurun_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  -- 終了時刻。延長などで終了時刻が未定のときは、Mirakurun の慣習どおり長さを 1 ミリ秒として扱い、end_undecided を立てる。
  end_at timestamptz NOT NULL,
  end_undecided boolean NOT NULL,
  is_free boolean NOT NULL,
  name text NOT NULL,
  description text NOT NULL,
  -- NFKC で正規化した番組名と説明 (設計書 3.5)。キーワードの照合と検索に使う。
  name_normalized text NOT NULL,
  description_normalized text NOT NULL,
  -- 詳細を、見出しの順に「見出し\n本文\n」とつないで NFKC で正規化したもの (設計書 3.5)。ルールの照合と番組の検索に使う。
  -- このカラムを足す前に書いた番組は NULL で、照合では extended から正規化し直す (#530)。
  extended_normalized text,
  -- 詳細 (見出しから本文への対応)、ジャンル、関連する番組 (イベント共有とイベントリレー)、音声の構成は、上流の JSON のまま持つ。
  extended jsonb NOT NULL,
  genres jsonb NOT NULL,
  related_items jsonb NOT NULL,
  audios jsonb NOT NULL DEFAULT '[]',
  -- 映像の解像度 (2160p、4320p など、Mirakurun の video.resolution)。上流が返さなければ NULL。BS4K と 8K を見分けるのに使う (#806)。
  video_resolution text,
  -- シリーズの記述子の話数 (Mirakurun の series.episode) と、再放送かどうか (series.repeat が 0 でない) (#1311)。
  -- 番組名から話数を読めないときに、アニメのエピソードを結びつけるのに使う。記述子がないか、話数が 0 なら NULL。
  series_episode integer,
  series_repeat boolean,
  -- エピソードの読み方 (設計書 4.4、episode.Parse) で番組名から読んだシリーズ名と、番組名、概要、記述子から読んだ話数 (#1564)。
  -- 録画の詳細に、続きの放送を出すときに引く。シリーズ名を読めない番組は空、話数を読めない番組は NULL。
  -- Go で読むので SQL では埋めない。このカラムを足す前に書いた番組 (NULL) は、全量の照合が埋める。
  series text,
  episode_number integer,
  -- 番組の検索のインデックスに入れる gram (#966、match.SearchGrams)。番組名、概要、詳細の 1 文字と 2 文字の gram で、番組名だけの gram にはマークを付ける。
  -- 検索は、キーワードが必ず含む gram をすべて持つ番組に候補を絞り、一致するかは Go の照合関数で決める。
  -- Go で作るので SQL では埋めない。このカラムを足す前に書いた番組 (NULL) は、全量の照合が少しずつ埋め、埋めるまでは候補に残す。
  search_grams text[],
  -- 終了時刻の決まった放送中の番組を上流が消した時刻 (設計書 3.3)。番組表と放送中の判定のために、end_at もこの時刻に縮める。
  -- 予約の追従は、end_at がこの時刻のままの番組では予約の終わりを縮めず、録画は予定の終わりまで録る (設計書 4.6、5.1)。
  -- 上流が番組を戻したら NULL に戻す。このカラムを知らない古いバイナリが番組を戻したときは end_at だけが戻るので、end_at がこの時刻と同じかで見分ける。
  vanished_at timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (service_id, event_id)
);

CREATE INDEX programs_start_at_idx ON programs (start_at);
CREATE INDEX programs_service_id_start_at_idx ON programs (service_id, start_at);
-- 続きの放送 (#1564) を、シリーズ名と放送の時刻で検索する。
CREATE INDEX programs_series_start_at_idx ON programs (series, start_at) WHERE (episode_number IS NOT NULL);
-- 作品名で始まるシリーズ名の番組 (#2023) を検索する。B-tree は行ごとに違う作品名の前方一致 (^@) に使えない。
CREATE INDEX programs_series_prefix_idx ON programs USING spgist (series) WHERE (episode_number IS NOT NULL);

-- EPG の変更の記録 (設計書 3.3)。反映のたびに、変更のあったサービスと時間帯を、通知のバージョンと一緒に残す。
-- 通知で届くのはバージョンだけなので、受け取った側は、自分が知っているバージョンより後の行を読んで、何が変わったかを知る。
CREATE TABLE epg_changes (
  version bigint NOT NULL,
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL
);

CREATE INDEX epg_changes_version_idx ON epg_changes (version);
CREATE INDEX epg_changes_created_at_idx ON epg_changes (created_at);

-- 放送が終わった番組 (設計書 3.4)。neko が、放送の終わりから猶予が過ぎた番組を programs から移す。
-- EID は再利用されうるので、サービスと eventId に開始時刻を加えた組で一意にする (設計書 3.2)。
CREATE TABLE program_archives (
  service_id bigint NOT NULL REFERENCES services (id),
  event_id bigint NOT NULL,
  mirakurun_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  end_undecided boolean NOT NULL,
  is_free boolean NOT NULL,
  name text NOT NULL,
  description text NOT NULL,
  name_normalized text NOT NULL,
  description_normalized text NOT NULL,
  -- programs の extended_normalized を移したもの。番組の検索に使う。カラムを足す前に移した番組は NULL で、検索では extended から正規化し直す (#852)。
  extended_normalized text,
  extended jsonb NOT NULL,
  genres jsonb NOT NULL,
  related_items jsonb NOT NULL,
  audios jsonb NOT NULL DEFAULT '[]',
  video_resolution text,
  series_episode integer,
  series_repeat boolean,
  -- 番組の検索のインデックスに入れる gram (#966)。programs.search_grams と同じ。
  search_grams text[],
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  archived_at timestamptz NOT NULL,
  PRIMARY KEY (service_id, event_id, start_at)
);

-- 過去の番組の検索は期間の指定が必須なので、期間で絞り込むインデックスを効かせる (設計書 3.4)。
CREATE INDEX program_archives_start_at_idx ON program_archives (start_at);
CREATE INDEX program_archives_service_id_start_at_idx ON program_archives (service_id, start_at);
-- 保持期間を過ぎたアーカイブを消すときに使う。
CREATE INDEX program_archives_end_at_idx ON program_archives (end_at);
-- 猶予が過ぎた番組を探すときに使う。
CREATE INDEX programs_end_at_idx ON programs (end_at);

-- 番組の検索で、キーワードの gram を持つ番組と、gram を埋めていない番組を検索する (#966)。
CREATE INDEX programs_search_grams_idx ON programs USING gin (search_grams);
CREATE INDEX programs_search_grams_null_idx ON programs (service_id, event_id) WHERE (search_grams IS NULL);
CREATE INDEX program_archives_search_grams_idx ON program_archives USING gin (search_grams);
CREATE INDEX program_archives_search_grams_null_idx ON program_archives (service_id, event_id, start_at) WHERE (search_grams IS NULL);

-- 予約 (設計書 4.1)。番組予約 (program) と時刻予約 (time) を持つ。ルール予約 (rule) はルールの照合が作る。
-- どの予約も番組情報のコピーを持ち、番組が EPG から消えても内容を表示できるようにする。
-- そのため programs への外部キーは張らない。
CREATE TABLE reservations (
  id uuid PRIMARY KEY,
  kind text NOT NULL CHECK (kind IN ('program', 'time', 'rule')),
  service_id bigint NOT NULL REFERENCES services (id),
  -- 番組予約とルール予約の番組の eventId。時刻予約では NULL。
  event_id bigint,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  -- 番組情報のコピー。時刻予約では、ユーザーが付けた名前だけを持つ。
  name text NOT NULL,
  -- 予約を作ったときの番組名 (#2908)。予約の追従で name が変わっても書き換えない。録り終えたときの番組名と比較し、
  -- 番組が別の番組に差し替わって、本来の番組が録画されなかったことを見分けるのに使う。時刻予約と、足す前に作った予約は NULL。
  reserved_name text,
  description text NOT NULL,
  extended jsonb NOT NULL,
  genres jsonb NOT NULL,
  enabled boolean NOT NULL DEFAULT true,
  -- イベントリレーがあるときに、リレー先の番組も自動で予約するかどうか (設計書 4.6)。
  follow_event_relay boolean NOT NULL DEFAULT true,
  -- 録画設定の上書き (設計書 4.7)。指定のない項目は全体の既定値を使う。
  settings jsonb NOT NULL,
  created_at timestamptz NOT NULL,
  -- 作成者と更新者。ルール予約は neko が作るので、ユーザーがいないことがある。
  created_by uuid REFERENCES users (id) ON DELETE SET NULL,
  updated_at timestamptz NOT NULL,
  updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
  -- チューナーの割り当ての結果 (設計書 4.5)。neko が計算し直すたびに書き換える。
  -- 状態は、まだ計算していない (pending)、正常 (ok)、一部のみ (partial)、競合 (conflict) のどれか。
  assignment_state text NOT NULL DEFAULT 'pending' CHECK (assignment_state IN ('pending', 'ok', 'partial', 'conflict')),
  -- 割り当てたチューナーの番号と、マージンを削った後の録画する予定の時刻。割り当てていなければ NULL。
  assigned_tuner bigint,
  planned_start_at timestamptz,
  planned_end_at timestamptz,
  -- チューナーを取り合っている相手の予約 (#1502、設計書 4.5)。競合か一部のみの予約にだけ入り、録画する予定の始まりの早い順に並べる。
  -- 相手の予約が消えても、次に割り当てを計算し直すまで残るので、参照の制約は付けない。
  assignment_peers uuid[] NOT NULL DEFAULT '{}',
  -- リレー予約の、リレー元の予約 (設計書 4.6)。
  relayed_from uuid REFERENCES reservations (id) ON DELETE SET NULL,
  -- 予約を Kotatsu が無効にした理由 (#1500)。人が無効にした予約 (#1504) と見分けるのに使う。人が無効にした予約と、有効な予約は NULL。
  -- 有効に戻すときに消す。このカラムを知らない古いバイナリが有効に戻すと残るので、理由は無効な予約でだけ読み、enabled との CHECK は付けない。
  -- recorded_episode は、ルール予約の録画の録り始めに、EIT[p/f] で同じエピソードを録画済みと分かったので、録画をやめたこと。
  disabled_reason text CHECK (disabled_reason IN ('recorded_episode')),
  -- disabled_reason が recorded_episode のとき、先に録った同じエピソードの録画のサービス。画面に局名を出すのに使う。分からなければ NULL。
  -- 録画履歴のサービスは消えていることがあるので、参照の制約は付けない。
  disabled_service_id bigint,
  -- 録り始めに同じエピソードかを確認し直すのを、やめるかどうか (#1500)。同じエピソードと分かって無効にした予約を、人が有効に戻したら立てる。
  -- 立てないと、録り始めにまた同じエピソードと分かって、録画をやめてしまう。
  episode_recheck_waived boolean NOT NULL DEFAULT false,
  CONSTRAINT reservations_event_check CHECK ((kind = 'time') = (event_id IS NULL)),
  CONSTRAINT reservations_time_check CHECK (start_at < end_at)
);

-- 録画の担当 (設計書 1.5)。neko が録画開始の少し前に行を書き、mikan が行をロックして取り、リースを延長しながら録画する。
CREATE TABLE recording_assignments (
  id uuid PRIMARY KEY,
  reservation_id uuid NOT NULL UNIQUE REFERENCES reservations (id) ON DELETE CASCADE,
  -- チューナーサーバーに渡す優先度 (設計書 1.6)。競合すると判定された録画は低くする。
  priority integer NOT NULL,
  -- 状態は、mikan を待つ (waiting)、録画中 (recording)、引き継ぎ待ち (handover)、終わった (finished) のどれか。
  state text NOT NULL CHECK (state IN ('waiting', 'recording', 'handover', 'finished')),
  -- mikan が取るたびに上げる世代番号。古い mikan は、リースを延長できないだけでは書き込みをやめず、延長で世代番号が進んでいた (ほかの mikan が取った) と分かったらやめる (設計書 1.5)。
  generation bigint NOT NULL,
  -- 担当の mikan のインスタンスと、リースの期限。誰も取っていなければ NULL。
  holder uuid,
  lease_expires_at timestamptz,
  -- ストリームを開いた mikan の世代番号。引き継ぎ待ちの古い mikan は、これが自分の世代より進んだら、ストリームを閉じる (設計書 5.4)。
  stream_generation bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 1 つの番組に対する予約は、常に 1 件だけにする (設計書 4.1)。
-- 番組は programs と同じく (サービス, eventId) で識別するので、放送時間が変わっても同じ予約のままになる。
-- 放送が終わって録画も終わった予約は、neko の追従 (設計書 4.6) が猶予の後に消し、EID の再利用で新しい番組を予約できなくならないようにする (#510)。
CREATE UNIQUE INDEX reservations_program_idx ON reservations (service_id, event_id) WHERE event_id IS NOT NULL;
CREATE INDEX reservations_start_at_idx ON reservations (start_at);
-- リレー元の予約を消すときに、リレー予約を探すのに使う。
CREATE INDEX reservations_relayed_from_idx ON reservations (relayed_from) WHERE relayed_from IS NOT NULL;

-- チューナーの構成 (設計書 3.6)。neko が、チューナーサーバーから定期的に、またイベントで取得して更新する。
-- チューナーの割り当て (neko) と、システムの状態の画面 (tenban) が読む。
-- 利用者のように刻々と変わる値は持たず、割り当てに使う構成だけを持つ。
CREATE TABLE tuners (
  -- チューナーサーバーでのチューナーの番号。
  tuner_index bigint PRIMARY KEY,
  name text NOT NULL,
  -- 受信できるチャンネル種別。1 本で複数の種別を受信できる機器もある。
  types text[] NOT NULL,
  is_available boolean NOT NULL,
  is_remote boolean NOT NULL,
  is_fault boolean NOT NULL,
  updated_at timestamptz NOT NULL
);

-- チューナーサーバー自身の予約 (EDCB の予約) が、チューナーを使う時間帯 (#1536、設計書 4.5)。
-- neko の割り当ては、この時間帯のチューナーを使わない。チューナーの一覧と同じく、変わったら丸ごと入れ替える。
CREATE TABLE tuner_occupancies (
  tuner_index bigint NOT NULL,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  PRIMARY KEY (tuner_index, start_at, end_at)
);

-- チューナーサーバーの状態 (設計書 3.7)。行は 1 つだけ持つ。
CREATE TABLE tuner_server_status (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  -- 接続できない間は縮退中とし、接続できなくなった日時を持つ。接続できていれば NULL。
  degraded_since timestamptz,
  -- 最後に接続に失敗した理由。
  last_error text NOT NULL,
  -- チューナーサーバーの時計 (HTTP の Date ヘッダー) と OS の時計の差 (ミリ秒)。分からなければ NULL。
  clock_skew_ms bigint,
  checked_at timestamptz NOT NULL,
  -- 録画している TS の TOT が示す放送の時刻と、mikan の OS の時計の差 (ミリ秒、#1309)。録画していない間は、最後に計測した値のまま。
  -- 分からなければ NULL。チューナーサーバーと Kotatsu の時計が同じ向きにずれても気付けるよう、Date ヘッダーとは別に持つ。
  broadcast_clock_skew_ms bigint,
  broadcast_clock_checked_at timestamptz,
  -- チューナーサーバーの種類 (tunerserver.Kind) と、名乗ったバージョン (#1538)。まだ分からなければ NULL。
  -- 接続できない間や判定に失敗したときは、最後に分かったものを残す。
  server_kind text,
  server_version text,
  -- 今の縮退を通知したかどうか (#3333)。登録した停止の予定の間に縮退し始めたら通知せず、予定が過ぎても続いていれば通知する。縮退中でなければ false。
  outage_notified boolean NOT NULL DEFAULT false
);

-- 管理者が登録した、チューナーサーバーを止める予定 (設計書 3.7、#3333)。この間は、接続できなくなっても通知しない。
CREATE TABLE tuner_server_downtimes (
  id uuid PRIMARY KEY,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL CHECK (end_at > start_at),
  created_at timestamptz NOT NULL
);

-- ルールのグループ (設計書 4.2、#1493)。ルールの一覧を分けて並べるための名前だけのもので、照合には関わらない。
-- ルールと同じく家族で共有する。position は一覧で並べる順 (小さいほど先)。
CREATE TABLE rule_groups (
  id uuid PRIMARY KEY,
  name text NOT NULL UNIQUE,
  position integer NOT NULL,
  created_at timestamptz NOT NULL,
  created_by uuid REFERENCES users (id) ON DELETE SET NULL,
  updated_at timestamptz NOT NULL,
  updated_by uuid REFERENCES users (id) ON DELETE SET NULL
);

-- ルール (設計書 4.2)。条件は match パッケージの型で検証し、スキーマのバージョンを付けて JSONB に保存する (設計書 8.3)。
CREATE TABLE rules (
  id uuid PRIMARY KEY,
  name text NOT NULL,
  memo text NOT NULL,
  enabled boolean NOT NULL,
  conditions jsonb NOT NULL,
  -- 録画設定の上書き (設計書 4.7)。
  settings jsonb NOT NULL,
  -- ルール自体の有効期間。番組の開始時刻がこの範囲に入るときだけ予約する。NULL なら区切らない。
  valid_from timestamptz,
  valid_until timestamptz,
  -- 重複の回避 (設計書 4.4)。同じ番組名を duplicate_window_days 日以内に録画済みなら予約しない。日数が NULL なら期間を区切らない。
  avoid_duplicates boolean NOT NULL,
  duplicate_window_days integer,
  -- ルール予約で、リレー先の番組も予約するかどうか (設計書 4.6)。
  follow_event_relay boolean NOT NULL,
  -- 局をまたいで同じエピソードをまとめ、最初の放送だけを予約するかどうか (設計書 4.4、#1498)。このカラムを足す前からあるルールは false。
  bundle_same_episodes boolean NOT NULL DEFAULT false,
  -- 追っているシリーズの前のエピソード (録画済みや予約済みのエピソードより話数の小さいもの) を予約しないかどうか (設計書 4.4、#1499)。
  -- 番組名を変えずに 1 話から数え直すシリーズを黙って飛ばさないよう、既定は false。このカラムを足す前からあるルールも false。
  skip_earlier_episodes boolean NOT NULL DEFAULT false,
  -- ルールが入るグループ (#1493)。グループを消すと NULL (一覧の「その他」) に戻る。
  group_id uuid REFERENCES rule_groups (id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL,
  created_by uuid REFERENCES users (id) ON DELETE SET NULL,
  updated_at timestamptz NOT NULL,
  updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT rules_valid_period_check CHECK (valid_from IS NULL OR valid_until IS NULL OR valid_from < valid_until),
  CONSTRAINT rules_duplicate_window_check CHECK (duplicate_window_days IS NULL OR duplicate_window_days > 0)
);

-- 予約と、一致したルールの多対多の関係 (設計書 4.1)。複数のルールに一致した番組も、予約は 1 件にまとめる。
CREATE TABLE reservation_rules (
  reservation_id uuid NOT NULL REFERENCES reservations (id) ON DELETE CASCADE,
  rule_id uuid NOT NULL REFERENCES rules (id) ON DELETE CASCADE,
  PRIMARY KEY (reservation_id, rule_id)
);

CREATE INDEX reservation_rules_rule_id_idx ON reservation_rules (rule_id);

CREATE INDEX rules_group_id_idx ON rules (group_id);

-- 保存先プールの設定 (設計書 5.6、11.2)。マウント先は各ロールの設定で与え、優先順位と容量の閾値を DB に置く。
-- 行がなければ、優先順位 0、容量の閾値 0 (容量の管理をしない) として扱う。
CREATE TABLE storage_pools (
  id text PRIMARY KEY,
  -- 選ばれる優先順位。大きいほど先に選ぶ。
  priority integer NOT NULL,
  -- 容量の閾値 (バイト)。空き容量がこれを下回ったら、保護されていない古い録画から消す。0 なら消さない。
  min_free_bytes bigint NOT NULL CHECK (min_free_bytes >= 0),
  -- 古い録画を消しても、空き容量が閾値を下回ったままになった日時。不足を何度も通知しないために使う。
  low_since timestamptz,
  updated_at timestamptz NOT NULL,
  -- 容量の管理 (設計書 6.1) が最後に計測した、ファイルシステムの容量と空き容量 (バイト) と、計測した日時。/metrics に出す (#957)。
  -- 計測していないか、設定から外したプールでは NULL。
  total_bytes bigint,
  free_bytes bigint,
  measured_at timestamptz,
  -- 容量の管理が録画を消しても、空きが増えなかった記録 (設計書 6.1)。続けて増えなかった削除で消したファイルの大きさの合計 (バイト)、
  -- そのうち自動削除を止める判断に数える分 (1 件の上限まで)、最後に消した日時と、消し始めてから計測した最も少ない空き容量 (バイト)。空きが増えるか、設定を保存すると、0 か NULL に戻す。
  unfreed_bytes bigint NOT NULL DEFAULT 0,
  unfreed_counted_bytes bigint NOT NULL DEFAULT 0,
  unfreed_at timestamptz,
  unfreed_free_bytes bigint,
  -- 消しても空きが増えないので、古い録画の自動削除を止めた日時。止めていなければ NULL。
  deletion_paused_at timestamptz
);

-- ユーザーがピン留めしたサービス (#485)。端末をまたいで同期し、ライブの一覧と番組表の「ピン留め」のタブに出す。
CREATE TABLE pinned_services (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, service_id)
);

-- サービスを消したときに、ピン留めを消すのに使う。
CREATE INDEX pinned_services_service_id_idx ON pinned_services (service_id);

-- 録画 (設計書 5.5、8.2)。1 つの予約の録画は、引き継ぎや再接続でファイルが分かれても、1 つの録画にまとめる。
CREATE TABLE recordings (
  id uuid PRIMARY KEY,
  -- EPGStation 互換の API (#431、設計書 9.8) で使う整数の ID。EPGStation からインポートした録画は、インポート元の ID を引き継ぐ。
  api_id bigint NOT NULL GENERATED BY DEFAULT AS IDENTITY UNIQUE,
  -- 録画した予約。予約を消しても録画は残すので、NULL にする。同じ予約で動いた先の放送を録り直すとき (設計書 5.1、#3396) も、NULL にする。
  reservation_id uuid UNIQUE REFERENCES reservations (id) ON DELETE SET NULL,
  service_id bigint NOT NULL REFERENCES services (id),
  -- 番組の eventId。時刻予約では NULL。
  event_id bigint,
  -- 番組情報。録画を始めたときの予約からコピーし、放送後に確定したものに置き換える。
  name text NOT NULL,
  -- 録画を始めたときの予約の reserved_name (#2908)。録り終えたときの name と違えば、本来の番組が録画されなかったとみなす。
  -- 時刻予約の録画、インポートした録画、足す前の録画は NULL。
  reserved_name text,
  description text NOT NULL,
  -- 番組の詳細 (見出しから本文への対応の JSON)。番組情報と同じく、予約からコピーし、確定したものに置き換える (#1646)。
  -- カラムを足す前の録画は、予約が残っていれば予約からコピーする。
  extended jsonb NOT NULL DEFAULT '{}'::jsonb,
  -- NFKC で正規化した番組名と概要 (設計書 3.5)。録画の検索に使う。カラムを足す前の録画は、kotatsu migrate が埋める。
  -- カラムを知らない古いバイナリが書いた録画では NULL になり、検索では正規化していない番組名と概要に当てる。
  name_normalized text,
  description_normalized text,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  -- 状態は、録画中 (recording)、完了 (completed)、ドロップあり (completed_with_errors)、途切れあり (partial)、中止 (stopped)、失敗 (failed) のどれか。
  state text NOT NULL CHECK (state IN ('recording', 'completed', 'completed_with_errors', 'partial', 'stopped', 'failed')),
  -- 失敗の理由 (設計書 5.5)。失敗していなければ NULL。
  failure_reason text CHECK (failure_reason IN (
    'tuner_unavailable', 'tuner_server_unreachable', 'stream_interrupted', 'storage_unavailable',
    'storage_full', 'program_not_found', 'cancelled', 'recorder_unavailable', 'tuner_preempted', 'tuning_refused'
  )),
  -- 失敗の理由に至った、最後のエラーの本文 (設計書 5.5、#1467)。上流のチューナーのホスト名などを含むので、管理者にだけ見せる。
  -- 失敗していないか、本文がなければ NULL。
  failure_detail text,
  -- 保護のマーク。容量の管理で消さない (設計書 6.1)。
  protected boolean NOT NULL DEFAULT false,
  -- ドロップ、エラー、スクランブルの集計 (設計書 5.3)。全 PID の合計。
  drops bigint NOT NULL DEFAULT 0,
  errors bigint NOT NULL DEFAULT 0,
  scrambled bigint NOT NULL DEFAULT 0,
  -- 判定対象のドロップ (設計書 5.3、5.5)。録画の状態と重複の回避の判定に使う。映像と音声の PID のドロップだけを数える。
  judged_drops bigint NOT NULL DEFAULT 0,
  -- ES の PID だけで出した、スクランブルされていたパケットの割合 (設計書 5.3、5.5、#1517)。録画を終えたときと、解析し直したときに書く。
  -- ES のパケットが少なくて判定しなかった録画と、判定する前の録画は NULL。
  scrambled_ratio double precision,
  -- スクランブルされたまま録れたという警告のマーク (設計書 5.5)。録画全体か、どれかのセグメントの割合が閾値を超えたら立てる。
  -- 失敗の理由にはせず、状態とは別に持つ。
  scramble_warning boolean NOT NULL DEFAULT false,
  -- 途切れた区間 (設計書 5.2)。[{"from": ..., "to": ...}] の形で、ストリームを開き直すまでの間を記録する。
  gaps jsonb NOT NULL DEFAULT '[]',
  -- 録画した TS のストリームの構成 (設計書 5.3、#2790)。録画中にセグメントを閉じるたびに書き直し、録画の解析でも書き直す。
  -- 記録する前に録った録画と、構成を読めなかった録画は NULL。
  stream_structure jsonb,
  -- 録画を始めたときの番組の音声の構成 (programs.audios のコピー)。時刻予約や、番組がないときは空にする。
  audios jsonb NOT NULL DEFAULT '[]',
  -- 録画を始めたときの番組の映像の解像度 (programs.video_resolution のコピー)。分からなければ NULL。
  video_resolution text,
  -- 録画を始めたときの予約のジャンル (reservations.genres のコピー)。予約を消しても、ジャンルで絞れるようにする (#468)。
  genres jsonb NOT NULL DEFAULT '[]',
  -- 録画を始めたときに予約に一致していたルール (最も古いもの) と、その名前 (#468)。ルールを消すと ID は NULL になり、名前は残る。
  -- 番組予約と時刻予約の録画は、どちらも NULL。
  rule_id uuid REFERENCES rules (id) ON DELETE SET NULL,
  rule_name text,
  -- 録画中に番組が EPG から消えたかどうか (設計書 5.1)。消えたら、予定の終わりまで録り続ける。
  program_lost boolean NOT NULL DEFAULT false,
  -- 録画中の TS の EIT[p/f] で、予約した番組が放送中になった日時と、放送中でなくなった日時 (設計書 5.1)。分からなければ NULL。
  broadcast_started_at timestamptz,
  broadcast_ended_at timestamptz,
  -- 番組の延長か繰り下げで、予定の終わりを過ぎても録っているときの、今決まっている録画の終わり (設計書 5.1、5.4)。録り続ける間は後ろへ動く。
  -- 録画を引き継ぐ mikan が、続きを録るかを決めるのに使う。予定の終わりまでに録り終えた録画では NULL。
  overtime_until timestamptz,
  -- 延長の上限 (設計書 5.1、#3317)。録画を始めたときの予定の終わりから 3 時間後の時刻で、番組がどこへ動いても変えない。
  -- 番組が翌日へ動いても、録画がチューナーを使い続けないようにする。番組と対応しない時刻予約の録画と、記録する前に始めた録画では NULL。
  extension_limit_at timestamptz,
  -- 番組が遅れて始まったので、それまでに書いた前の番組の TS を消し、放送中になるまで待ってから書き始めたかどうか (#1046)。
  -- 待った録画は、冒頭が欠けたかを、予定の開始でなく放送の開始と比較して確認する。
  waited_for_broadcast boolean NOT NULL DEFAULT false,
  -- 予約した番組が、予定の終わりまで EIT[p/f] の放送中にも次の番組にも出てこなかったかどうか。録った TS は残す。
  -- 遅れて始まるのを待った番組が延長の上限まで放送中にならなかったときも立てる。このときは、前の番組の TS を残さない (#1046)。
  not_broadcast boolean NOT NULL DEFAULT false,
  -- not_broadcast のとき、予定の時間に放送されていた番組の eventId。
  aired_event_id bigint,
  -- 実際に録画を始めた日時と、終えた日時。録画中なら終えた日時は NULL。
  recorded_from timestamptz NOT NULL,
  recorded_until timestamptz,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 失敗の理由ごとの、録画の失敗の累計と、最後に失敗した日時 (設計書 5.5、11.3、#960)。
-- 録画が失敗に変わった文の中で足す。録画を消しても減らないので、/metrics で増え続けるカウンターとして出せる。
-- マイグレーションが理由ごとに 0 件の行を作っておき、一度も失敗していない理由も 0 として出す。
CREATE TABLE recording_failure_counts (
  reason text PRIMARY KEY CHECK (reason IN (
    'tuner_unavailable', 'tuner_server_unreachable', 'stream_interrupted', 'storage_unavailable',
    'storage_full', 'program_not_found', 'cancelled', 'recorder_unavailable', 'tuner_preempted', 'tuning_refused'
  )),
  count bigint NOT NULL DEFAULT 0,
  -- 一度も失敗していなければ NULL。
  last_failed_at timestamptz,
  -- 管理者が累計を 0 に戻した日時 (#1035)。戻していなければ NULL。カウンターの作成の時刻にして、受け手にリセットを伝える。
  reset_at timestamptz
);

-- スクランブルされたまま録れた録画を、管理者に通知する様子 (設計書 6.2、#1517)。行は 1 つだけ持ち、初めて判定したときに作る。
-- 録画を終えるたびに、判定できた録画が続けて警告だったかを数える。同時に録画を終える mikan が数え間違えないよう、行を更新する文で数える。
CREATE TABLE scramble_alerts (
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  -- 判定できた録画が、続けてスクランブルされたままだった数。スクランブルされていない録画を判定したら 0 に戻す。
  consecutive bigint NOT NULL,
  -- 最後に管理者に通知した日時。まだ通知していなければ NULL。
  notified_at timestamptz,
  updated_at timestamptz NOT NULL
);

-- ライブで、スクランブルされたまま届くと決めたサービスと、決めた日時 (設計書 7.1、#1517)。サービスごとに最後に決めた 1 行だけを持つ。
-- 決めた kyusu か tenban が書き、バージョンの通知で、プレイヤーの購読を受けている tenban に通知する。
-- 上流から消えたサービスも書けるよう、services は参照しない。
CREATE TABLE live_scramble_verdicts (
  service_id bigint PRIMARY KEY,
  decided_at timestamptz NOT NULL
);

-- 録画ファイル (設計書 5.2、5.6、8.2)。セグメントは、ストリームを開き直すたびに作る。
-- インデックス、代表画像、プレビュー画像のような生成ファイルは記録しない。データディレクトリの、セグメントのファイルの ID のディレクトリに置く。
CREATE TABLE recording_files (
  id uuid PRIMARY KEY,
  recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
  -- 種類は、TS のセグメント (segment) か、その他のファイル (other)。
  -- その他のファイルは、EPGStation からインポートした、エンコード済みの MP4 のような TS 以外のファイル (設計書 6.3) と、
  -- 録画を終えた後に Kotatsu が変換した MP4 (#1253)。
  kind text NOT NULL CHECK (kind IN ('segment', 'other')),
  -- 保存先プールの ID と、プール内の相対パス (設計書 5.6)。
  pool_id text NOT NULL,
  path text NOT NULL,
  size bigint NOT NULL,
  -- ファイルが表す時間の範囲。書いている間は、終わりを NULL にする。
  started_at timestamptz NOT NULL,
  ended_at timestamptz,
  -- セグメントの PID ごとの品質の集計 (#473)。[{pid, kind, packets, drops, errors, scrambled}] の形で、セグメントを閉じるときに書く。
  -- セグメント以外と、書き終えていないセグメントと、これを足す前に閉じたセグメントは NULL。
  pid_stats jsonb,
  -- セグメントの映像のシーケンスヘッダーか SPS から読んだ映像の形式 (#1310)。{codec, width, height, interlaced, frameRate} の形で、
  -- セグメントを閉じるときと、録画を解析したときに書く。読めなかったセグメントと、セグメント以外は NULL。
  video jsonb,
  -- セグメントを書いたストリームを受信していたチューナーの、チューナーサーバーでの番号と名前 (#1467)。ストリームを開いたときに、
  -- 応答の X-Mirakurun-Tuner-User-ID を /api/tuners の利用者と照合して見つける。tuners の行は書き換わるので、コピーを持つ。
  -- 見つけられなかったセグメントと、セグメント以外は NULL。名前は上流のホスト名を含むことがあるので、管理者にだけ見せる。
  tuner_index bigint,
  tuner_name text,
  -- Kotatsu が録画を変換した MP4 (#1253) のフレームレート (#1509)。インターレースをフィールドごとに 1 フレームにしたら 60、
  -- フレームごとに解除したら 30。プログレッシブの映像は、元のフレームレートを丸めた値。変換を終えたときに書く。
  -- セグメントと、EPGStation からインポートしたファイルと、これを足す前に変換した MP4 は NULL。
  transcode_frame_rate integer,
  -- Kotatsu が書いていない、プールにあった TS をインポートしたファイルかどうか (kotatsu import files、#1734)。
  -- 録画を消しても、ファイルは消さずに残し (生成ファイルは消す)、容量の管理で消す対象にも、ファイル名の付け直しの対象にもしない。
  external boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL,
  UNIQUE (pool_id, path)
);

CREATE INDEX recording_files_recording_id_idx ON recording_files (recording_id, started_at);

-- セグメントをつないだときの、元のセグメントのバイトの位置と、つないだファイルのバイトの位置の差 (#2398、設計書 5.4)。
-- つないだファイルは、前のセグメントに、次のセグメントの重なりより後をそのまま続けたものなので、差はセグメントごとに一定になる。
-- つなぐ前に開いた録画を流している間に、元のセグメントのファイルが消えたら、つないだファイルの同じ位置から流し続けるのに使う。
CREATE TABLE recording_join_shifts (
  -- 元のセグメントのファイルの ID。最初のセグメントは、つないだファイルと同じ ID で、差は 0。
  file_id uuid PRIMARY KEY,
  -- つないだファイルの ID。録画を消すと、ファイルの行と一緒に消える。
  joined_file_id uuid NOT NULL REFERENCES recording_files (id) ON DELETE CASCADE,
  -- 元のセグメントの位置に足すと、つないだファイルの位置になるバイト数。
  shift bigint NOT NULL,
  created_at timestamptz NOT NULL
);

CREATE INDEX recording_join_shifts_joined_file_id_idx ON recording_join_shifts (joined_file_id);

-- 録画中の録画の、書いているセグメントの様子 (#829、設計書 5.3)。mikan が 10 秒ごとに書き、システムの状態の画面と
-- /metrics が読む。セグメントを閉じたら 0 に戻す (閉じたセグメントの数は、recordings と recording_files に足すため)。
-- 引き継ぎで 2 つの mikan が同じ録画を書く間は、後から書いた方が残る。
CREATE TABLE recording_live_stats (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  -- 書いているセグメントのバイト数と、ドロップ、エラー、スクランブルの数。
  bytes bigint NOT NULL,
  drops bigint NOT NULL,
  errors bigint NOT NULL,
  scrambled bigint NOT NULL,
  -- 直前の間隔で書いたビットレート (bps)。
  bitrate bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 録画の CM の区間を見分けた記録 (設計書 6.1、#479)。nekonote のジョブが、録画を終えた後に、見分け方 (detector) ごとに書く。
-- 行があれば、見分けたことを表す (CM が見つからなくても書く)。見分け方を修正したらバージョンを上げ、古いバージョンの録画を見分け直せるようにする。
CREATE TABLE recording_cm_detections (
  recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
  detector text NOT NULL,
  detector_version integer NOT NULL,
  detected_at timestamptz NOT NULL,
  -- いつもの見分け方で決められなかった理由 (#1508)。ロゴで決められなかったときなどに書く。決められたら空。
  note text NOT NULL DEFAULT '',
  -- 映像の欠け (映像をデコードできなかった所) の長さの合計 (ミリ秒、#1508)。測れない見分け方では 0。
  video_missing_ms bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (recording_id, detector)
);

-- 見分けた CM の区間。見分け直したら、同じ見分け方の区間をすべて置き換える。
-- 始まりと終わりは、録画を始めた日時 (recordings.recorded_from) からのミリ秒。途切れた区間も、時間に含めて数える。
CREATE TABLE recording_cm_sections (
  recording_id uuid NOT NULL,
  detector text NOT NULL,
  start_offset_ms bigint NOT NULL CHECK (start_offset_ms >= 0),
  end_offset_ms bigint NOT NULL,
  PRIMARY KEY (recording_id, detector, start_offset_ms),
  FOREIGN KEY (recording_id, detector) REFERENCES recording_cm_detections (recording_id, detector) ON DELETE CASCADE,
  CHECK (end_offset_ms > start_offset_ms)
);

-- CM の区間を見分けた材料 (#1507)。デコードで得た数値 (フレームの時刻、ロゴの点数など) を縮めて残し、規則を変えても録画を読み直さずに判定し直す。
-- 録画と見分け方ごとに 1 件で、見分け直したら置き換える。data の形式は format_version で見分け、違うバージョンは使わずに読み直す。
CREATE TABLE recording_cm_materials (
  recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
  detector text NOT NULL,
  format_version integer NOT NULL,
  data bytea NOT NULL,
  created_at timestamptz NOT NULL,
  PRIMARY KEY (recording_id, detector)
);

-- 録画の音声から自動生成した字幕 (設計書 6.1、#1682)。録画ごとに最後に生成した 1 つだけを持つ。
-- cues は、{startMs, endMs, text} の配列。時刻は、CM の区間と同じく、録画を始めた日時からの時間 (セグメントの最初の I フレームを 0 にしたもの)。
-- 字幕は録画ごとに数千件になり、いつもまとめて読み書きするので、行に分けずに JSONB にする。
-- 字幕の文で探すときも (#2214、設計書 3.5)、行に分けずに、録画ごとの gram (search_grams) で粗く絞り、当たった録画の cues を Go で照らす。
CREATE TABLE recording_auto_captions (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  -- model は、生成に使ったモデルのファイルの名前。
  model text NOT NULL,
  -- generator_version は、生成の仕方のバージョン。生成の仕方を変えたら上げる。
  generator_version integer NOT NULL,
  generated_at timestamptz NOT NULL,
  cues jsonb NOT NULL,
  -- search_grams は、字幕の文を正規化して作った検索の gram (match.TextGrams)。
  search_grams text[] NULL,
  -- search_grams_generated_at は、search_grams を作った字幕の generated_at。generated_at と違えば、gram は今の字幕のものでない。
  -- カラムを知らない古いバイナリが字幕を書き直すと、gram は古いまま残るので、この日時で見分け、検索の候補に残す。
  search_grams_generated_at timestamptz NULL,
  -- scenes_matched_at は、字幕キーワード (設計書 6.6、#3277) と照合した字幕の generated_at。generated_at と違えば、今の字幕はまだ照合していない。
  scenes_matched_at timestamptz NULL
);

-- まだ字幕キーワードと照合していない字幕を検索するのに使う。
CREATE INDEX recording_auto_captions_scenes_unmatched_idx ON recording_auto_captions (recording_id) WHERE scenes_matched_at IS DISTINCT FROM generated_at;

CREATE INDEX recording_auto_captions_search_grams_idx ON recording_auto_captions USING gin (search_grams);
-- gram が今の字幕のものでない字幕。検索で gram のインデックスと OR で合わせて読み、kotatsu migrate で作り直す字幕を探すのにも使う。
CREATE INDEX recording_auto_captions_stale_search_grams_idx ON recording_auto_captions (recording_id)
  WHERE search_grams_generated_at IS DISTINCT FROM generated_at;

-- 録画の TS から取り出した ARIB 字幕の文 (設計書 6.1、7.4、#2217)。録画ごとに最後に取り出した 1 つだけを持つ。
-- cues は、recording_auto_captions と同じく {startMs, endMs, text} の配列で、時刻は録画を始めた日時からの時間。
-- 字幕のない録画も、取り出したことが分かるよう、空の配列で行を残す。
CREATE TABLE recording_arib_captions (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  -- extractor_version は、取り出し方のバージョン。取り出し方を変えたら上げる。
  extractor_version integer NOT NULL,
  extracted_at timestamptz NOT NULL,
  cues jsonb NOT NULL,
  -- search_grams は、字幕の文を正規化して作った検索の gram (match.TextGrams)。cues と一緒に書くので、いつも今の cues のもの。
  search_grams text[] NOT NULL,
  -- scenes_matched_at は、字幕キーワード (設計書 6.6、#3277) と照合した字幕の extracted_at。extracted_at と違えば、今の字幕はまだ照合していない。
  scenes_matched_at timestamptz NULL
);

-- まだ字幕キーワードと照合していない字幕を検索するのに使う。
CREATE INDEX recording_arib_captions_scenes_unmatched_idx ON recording_arib_captions (recording_id) WHERE scenes_matched_at IS DISTINCT FROM extracted_at;

CREATE INDEX recording_arib_captions_search_grams_idx ON recording_arib_captions USING gin (search_grams);

-- 置き換える文字を引けなかった字幕と文字スーパーの外字 (設計書 7.4、#2926)。管理者が /admin/captions でまとめて登録できるよう、
-- 字幕の文の取り出しと、視聴の画面が送ったものを集める。外字は画像の MD5 で見分ける。誰の画面で出たかは持たない。
-- 登録した外字の行は、登録したときに消す。録画で見つけたものと、画面で出ただけのもののそれぞれで、最後に出た日時の新しいものから
-- 2,000 件までにする。画面から多く送られても、録画で見つけた外字を押し出さないためである。
CREATE TABLE unknown_drcs (
  md5 text PRIMARY KEY CHECK (md5 ~ '^[0-9a-f]{32}$'),
  width smallint NOT NULL,
  height smallint NOT NULL,
  -- depth は、階調の数。pattern は、画素の並び (1 画素あたり、階調の数の 2 を底とする対数のビットを、左上から行の順に詰めたもの)。
  depth smallint NOT NULL,
  pattern bytea NOT NULL,
  -- occurrences は、出た回数。字幕の文の取り出しでは録画ごとに、画面ではページを開くごとに 1 回と数える。
  occurrences bigint NOT NULL,
  first_seen_at timestamptz NOT NULL,
  last_seen_at timestamptz NOT NULL,
  -- first_recording_id は、字幕の文の取り出しで初めて見つけた録画。画面で出たものと、録画を消したものは NULL。
  first_recording_id uuid REFERENCES recordings (id) ON DELETE SET NULL
);

CREATE INDEX unknown_drcs_last_seen_at_idx ON unknown_drcs (last_seen_at);

-- 字幕の自動生成に使うモデルのうち、管理者が画面からダウンロードして、データディレクトリの既定の場所に置いたもの (#1682、設計書 6.1)。
-- 種類ごとに 1 つ。ダウンロードするジョブ (nekonote) が、ファイルを置き換えた後に書き、画面から消すと消す。
-- 手で置いたファイルには行がないので、画面は、ファイルの大きさが行と違えば、手で置いたものとして出す。
CREATE TABLE caption_models (
  -- kind は、モデルの種類。WHISPER (書き起こし) か VAD (声のある区間)。
  kind text PRIMARY KEY,
  -- model_id は、コードに固定したモデルの一覧の ID。
  model_id text NOT NULL,
  -- size と sha256 は、置いたファイルの大きさ (バイト) と SHA-256 (16 進)。
  size bigint NOT NULL,
  sha256 text NOT NULL,
  installed_at timestamptz NOT NULL
);

-- 録画を一覧で新しい順に並べ、ページを送るのに使う。
CREATE INDEX recordings_recorded_from_id_idx ON recordings (recorded_from DESC, id DESC);

-- ルールで録画を絞るのと、ルールを消したときに録画の rule_id を NULL にするのに使う (#468)。
CREATE INDEX recordings_rule_id_idx ON recordings (rule_id) WHERE rule_id IS NOT NULL;
-- 番組表で、番組の録画があるかをまとめて引く (#1278)。
CREATE INDEX recordings_service_id_event_id_idx ON recordings (service_id, event_id);
-- 録画中の録画を探すのと、状態ごとに録画を数えるのに使う。
CREATE INDEX recordings_state_idx ON recordings (state);
-- 失敗の理由ごとに録画を数えるのと、「中止」の状態を足す前のバイナリが失敗 (cancelled) にした録画を探すのに使う。
CREATE INDEX recordings_failure_reason_idx ON recordings (failure_reason) WHERE failure_reason IS NOT NULL;

-- 録画のタグ (設計書 8.2)。名前は、前後の空白を落として重ならないようにする。
CREATE TABLE tags (
  id uuid PRIMARY KEY,
  name text NOT NULL UNIQUE,
  created_at timestamptz NOT NULL
);

CREATE TABLE recording_tags (
  recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
  tag_id uuid NOT NULL REFERENCES tags (id) ON DELETE CASCADE,
  PRIMARY KEY (recording_id, tag_id)
);

-- タグで録画を絞り込むのに使う。
CREATE INDEX recording_tags_tag_id_idx ON recording_tags (tag_id, recording_id);

-- ユーザーごと、録画ごとの再生位置 (設計書 8.2)。続きから再生するのに使う。
CREATE TABLE watch_progress (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
  -- 録画の始まりからの再生位置 (ミリ秒)。
  position_ms bigint NOT NULL CHECK (position_ms >= 0),
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, recording_id)
);

-- 録画を消すときに、その録画の再生位置を消すのに使う。
CREATE INDEX watch_progress_recording_id_idx ON watch_progress (recording_id);
-- 保持期間を過ぎた再生位置を消すのに使う (#1366)。
CREATE INDEX watch_progress_updated_at_idx ON watch_progress (updated_at);

-- ユーザーごとの、視聴済みにした録画 (設計書 7.5、8.2、#2183)。録画の一覧で、視聴済みのマークを出すのに使う。
-- 再生位置を保存したときに、終わりの近くまで見ていたら付けるか (playback)、録画の詳細と一覧から手で付ける (manual)。
-- 再生位置 (watch_progress) は消せて、保持期間でも消えるが、視聴済みの記録は、ユーザーが取り消すまで残す。
CREATE TABLE recording_watched (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  recording_id uuid NOT NULL REFERENCES recordings (id) ON DELETE CASCADE,
  source text NOT NULL CHECK (source IN ('playback', 'manual')),
  watched_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, recording_id)
);

-- 録画を消すときに、その録画の視聴済みの記録を消すのに使う。
CREATE INDEX recording_watched_recording_id_idx ON recording_watched (recording_id);

-- ユーザーごと、ライブラリのファイルごとの再生位置 (設計書 5.8、8.2、#1734)。録画として登録していない TS を、続きから再生するのに使う。
-- ファイルは DB に行を持たないので、ライブラリの名前、パス、大きさ、更新日時から作った ID (file_id) で見分ける。
-- ファイルを書き換えると ID が変わり、前の再生位置は使わない。保持期間は録画の再生位置 (watch_progress) と同じ。
CREATE TABLE library_watch_progress (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  file_id text NOT NULL CHECK (file_id ~ '^[0-9a-f]{32}$'),
  -- ファイルの始まりからの再生位置 (ミリ秒)。
  position_ms bigint NOT NULL CHECK (position_ms >= 0),
  updated_at timestamptz NOT NULL,
  -- ファイルのあるライブラリの名前と、ライブラリの中のパス (filelib.Ref)。ホームの「続きから見る」で、ファイルを開き直すのに使う (#2297)。
  -- file_id はハッシュで、ファイルに戻せないので持つ。これらを持つ前に保存した行は NULL で、次に保存したときに埋まる。
  library text,
  path text,
  -- ファイルの名前。続きから見るのカードに出す。
  name text,
  -- 保存したときのファイルの再生の長さ (ミリ秒)。インデックスを作っている途中なら見込み。分からなければ NULL。
  -- 見終えたファイルを、続きから見るの一覧から外すのに使う。
  duration_ms bigint CHECK (duration_ms >= 0),
  PRIMARY KEY (user_id, file_id),
  CHECK ((library IS NULL) = (path IS NULL) AND (path IS NULL) = (name IS NULL))
);

-- 保持期間を過ぎた再生位置を消すのに使う (#1366)。
CREATE INDEX library_watch_progress_updated_at_idx ON library_watch_progress (updated_at);

-- 録画履歴 (設計書 4.4)。重複の回避に使う。正常に終了し、ドロップが閾値以下で、スクランブルの警告のない録画だけを記録し、録画を削除しても残す。
CREATE TABLE recording_history (
  id uuid PRIMARY KEY,
  service_id bigint NOT NULL REFERENCES services (id),
  -- 重複の判定に使う、番組名を正規化したもの。[新] や [再] のような記号を取り除き、話数は残す。
  title_key text NOT NULL,
  -- 画面に出す、元の番組名。
  name text NOT NULL,
  -- 局をまたいで同じエピソードをまとめる (#1498) ときに、エピソードを読み取るのに使う、録画の概要と、番組のシリーズの記述子の話数。
  -- カラムを足す前の履歴と、ほかの録画ソフトからインポートした履歴は、概要が空で、話数が NULL。
  description text NOT NULL DEFAULT '',
  series_episode integer,
  -- 録画が 1 つのエピソードに結びついたときの、しょぼいカレンダーの TID と話数 (設計書 3.8)。なければ NULL。
  syobocal_tid integer,
  anime_count double precision,
  -- 録画が TMDB のエピソードに結びついたときの、作品の ID とシーズンとエピソードの番号 (設計書 3.9)。なければ NULL。
  -- ドラマの続きの放送 (#1564) で、録画済みのエピソードを外すのに使う。録画を消すと録画の結びつきも消えるので、履歴にコピーして残す。
  tmdb_series_id integer,
  tmdb_season_number integer,
  tmdb_episode_number integer,
  -- ほかの録画ソフトからインポートした履歴かどうか。インポートした履歴は、録画済みのエピソードを見る期間で切らない (#1498)。
  imported boolean NOT NULL DEFAULT false,
  -- 番組名から読んだシリーズ名 (作品名と編と期。半角に寄せ、小文字にし、空白を除いたもの。設計書 4.4)。
  -- 前のエピソードを録らない (#1499) ときに、候補の放送のシリーズ名で履歴を検索するのに使う。エピソードの読み方は Go で書くので、Go で書き込む。
  -- カラムを足す前の履歴と、カラムを知らない古いバイナリが書いた履歴は NULL で、kotatsu migrate が埋める。
  series text,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL,
  -- 記録した Kotatsu の録画 (#1517)。解析し直して、スクランブルの警告が変わったときに、履歴を合わせて直すのに使う。
  -- 録画を消しても履歴は残すので、NULL にする。EPGStation からインポートした履歴と、これを足す前に記録した履歴も NULL。
  recording_id uuid REFERENCES recordings (id) ON DELETE SET NULL
);

-- 録画の履歴を、録画で検索するのに使う (#1517)。録画を消すときの ON DELETE SET NULL でも検索する。
CREATE INDEX recording_history_recording_id_idx ON recording_history (recording_id);

-- 重複の回避の照合で、(正規化した番組名, サービス) と期間で検索する (設計書 4.4)。
-- EPGStation では、このインデックスがないために照合が全件を走査し、利用者が手でインデックスを足していた。
CREATE INDEX recording_history_title_key_service_id_end_at_idx ON recording_history (title_key, service_id, end_at);

-- 前のエピソードを録らない (#1499) 照合で、候補の放送のシリーズ名で履歴を検索する。期間で切らないので、インデックスがなければ全件を読む。
CREATE INDEX recording_history_series_idx ON recording_history (series);
-- 作品名で始まるシリーズ名の履歴 (#2023) を検索する。B-tree は行ごとに違う作品名の前方一致 (^@) に使えない。
CREATE INDEX recording_history_series_prefix_idx ON recording_history USING spgist (series);

-- ドラマの続きの放送 (#1564) で、録画済みのエピソードを TMDB の作品で検索する。
CREATE INDEX recording_history_tmdb_series_id_idx ON recording_history (tmdb_series_id) WHERE (tmdb_series_id IS NOT NULL);

-- 番組表ビュー (設計書 10.3)。番組表に適用する条件を、ユーザーごとに名前を付けて保存する。
-- 条件は、ジャンルの包含と除外、番組の最短の長さ、無料放送だけかどうか、チャンネルの並び、番組のないチャンネルを隠すかどうか。
CREATE TABLE guide_views (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name text NOT NULL,
  -- 条件。ジャンルの包含と除外、最短の長さ、無料放送だけかどうか、チャンネルの並びを持つ。
  settings jsonb NOT NULL,
  hide_empty_services boolean NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

CREATE UNIQUE INDEX guide_views_user_id_name_idx ON guide_views (user_id, name);

-- 視聴ルール (設計書 4.8)。条件に一致する番組に、ルールの持ち主の視聴予約を自動で付ける。
-- 録画ルール (rules) は家族で共有するが、視聴ルールはユーザーごとの個人のものなので、分けて持つ。
-- 条件は、録画ルールと同じ形 (型付きの JSONB) で持ち、同じ照合関数で照合する。
CREATE TABLE watch_rules (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name text NOT NULL,
  enabled boolean NOT NULL,
  conditions jsonb NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- ユーザーごとに、作った順に引くのに使う。
CREATE INDEX watch_rules_user_id_created_at_idx ON watch_rules (user_id, created_at, id);

-- 視聴予約 (設計書 4.8)。録画はせず、放送の少し前に、予約したユーザーだけに通知する。
-- 録画予約と違ってチューナーを使わない個人のものなので、reservations とは分ける。
-- 番組は (サービス, eventId) で持ち、放送時間が変わっても通知の時刻が付いていく。番組が EPG から消えたら消す。
CREATE TABLE watch_reservations (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  event_id bigint NOT NULL,
  created_at timestamptz NOT NULL,
  -- 視聴予約を作った視聴ルール。手で付けた視聴予約では NULL。
  -- 視聴ルールを消すと、放送の前の視聴予約は消し (#1268)、放送が始まった番組のものは NULL にして、手で付けたものと同じく扱う。
  watch_rule_id uuid REFERENCES watch_rules (id) ON DELETE SET NULL,
  -- 見たいリストの作品の放送の通知 (#1234) が付けた視聴予約かどうか。手で付け直したら、手で付けたものにする。
  from_wishlist boolean NOT NULL DEFAULT false,
  PRIMARY KEY (user_id, service_id, event_id)
);

-- 番組ごとに引く (通知のジョブと、番組が消えたときの片付け) のに使う。
CREATE INDEX watch_reservations_service_id_event_id_idx ON watch_reservations (service_id, event_id);

-- 視聴ルールを消したときに、作った視聴予約を検索するのに使う。
CREATE INDEX watch_reservations_watch_rule_id_idx ON watch_reservations (watch_rule_id);

-- ユーザーが手で外したか、通知を送った視聴予約の番組 (設計書 4.8)。視聴ルールに一致しても、付け直さない。
-- 番組が programs からなくなったら (アーカイブに移ったか、EPG から消えたら)、照合のときに消す。
CREATE TABLE watch_rule_dismissals (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  event_id bigint NOT NULL,
  created_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, service_id, event_id)
);

-- バックアップから戻した後、番組表に戻るのを待つ番組 (設計書 4.8、11.4)。programs はバックアップに入れないので、戻した直後は、
-- 視聴予約と手で外した記録の番組がどれも見つからない。EPG から消えた番組として片付けないよう、待つ番組をここに持つ。
-- ふつうの運用では空で、バックアップするときに、視聴予約と手で外した記録のある番組の時刻を programs から読んで、このテーブルの行として書く。
CREATE TABLE awaited_programs (
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  event_id bigint NOT NULL,
  -- バックアップしたときの番組の時刻。終了時刻が未定なら、programs と同じく、end_at は始まりとほぼ同じ時刻になる。
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  end_undecided boolean NOT NULL,
  PRIMARY KEY (service_id, event_id)
);

-- キャプチャ (設計書 7.5、#908)。視聴画面で撮った画像を、撮ったユーザーだけのものとして残す。画像は、データディレクトリの
-- 「captures/ユーザーの ID/キャプチャの ID.png」に置き、行には撮った場面の情報を持つ。枚数の上限は設けない。
CREATE TABLE captures (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- 録画で撮ったときの録画。録画を消してもキャプチャは残すので、NULL にする。ライブとタイムシフトで撮ったものも NULL。
  recording_id uuid REFERENCES recordings (id) ON DELETE SET NULL,
  -- 録画で撮ったときの、録画の始まりからの再生位置 (ミリ秒)。撮った場面から再生するのに使う。
  -- ライブラリのファイルで撮ったときは、ファイルの再生の 0 秒からの位置 (#2931)。
  position_ms bigint CHECK (position_ms >= 0),
  -- ライブラリのファイルで撮ったときの、ライブラリの名前、ライブラリの中のパス、撮ったときのファイルの ID (#2931、設計書 5.8)。
  -- ファイルの ID は大きさと更新日時から作るので、ファイルを書き換えたら変わる。変わっていたら、撮った場面へのリンクを出さない。
  -- 録画やライブで撮ったものは、どれも NULL。
  library_name text,
  library_path text,
  library_file_id text,
  -- ライブラリのファイルの 3 つは揃えて持ち、録画で撮ったものはライブラリのファイルを持たない。
  CHECK ((library_name IS NULL) = (library_path IS NULL) AND (library_name IS NULL) = (library_file_id IS NULL)
    AND (recording_id IS NULL OR library_name IS NULL)),
  service_name text NOT NULL,
  -- 番組名。番組が分からなければ NULL。
  program_name text,
  -- NFKC で正規化したサービス名と番組名 (設計書 3.5)。キャプチャを探すのに使う。番組名が分からなければ空にする。
  service_name_normalized text NOT NULL,
  program_name_normalized text NOT NULL,
  -- 撮ったときに出ていた字幕の文 (#458)。出ていなければ NULL。
  caption text,
  -- NFKC で正規化した字幕の文 (設計書 3.5、#2084)。キャプチャを探すのに使う。字幕が出ていなければ空にする。
  -- NULL は、カラムを足す前に撮ったか、カラムを知らない古いバイナリが書いたキャプチャで、kotatsu migrate が埋める。
  caption_normalized text,
  -- 撮った場面の放送時刻と、撮った時刻 (端末の時計)。
  broadcast_at timestamptz NOT NULL,
  taken_at timestamptz NOT NULL,
  -- 画像の大きさ (バイト)。
  size bigint NOT NULL,
  created_at timestamptz NOT NULL
);

-- ユーザーのキャプチャを、新しい順に引くのに使う。
CREATE INDEX captures_user_id_created_at_idx ON captures (user_id, created_at DESC, id DESC);
-- 録画を消したときに、録画の参照を NULL にするのに使う。
CREATE INDEX captures_recording_id_idx ON captures (recording_id);

-- ほかの録画ソフトからインポートしたデータの、インポート元の ID と、インポートで作った行の対応 (設計書 6.3)。
-- インポートを何度実行しても、同じデータを二重にインポートしないために使う。
-- インポートした後に Kotatsu で消した行も、インポートし直さないよう、対応は残す。そのため target_id には外部キーを付けない。
-- プールにある TS からインポートした録画を、見つからない録画として片付けたときだけは、対応も消す (#3302)。
CREATE TABLE import_sources (
  -- インポート元。epgstation、edcb、files (プールにある TS) のどれか。
  source text NOT NULL,
  -- 同じ種類のインポート元が 2 つ以上あるときに、利用者が付けた名前 (#3300)。付けなければ空。
  instance text NOT NULL DEFAULT '',
  -- インポート元のデータの種類 (rule、reserve、recorded、recorded_history)。
  kind text NOT NULL,
  -- インポート元での ID。
  source_id bigint NOT NULL,
  -- インポートで作った行の ID。種類によって、ルール、予約、録画、録画履歴のどれかを指す。
  target_id uuid NOT NULL,
  created_at timestamptz NOT NULL,
  PRIMARY KEY (source, instance, kind, source_id)
);

-- タイムシフトで常時録るチャンネルと、その保持時間 (設計書 5.7)。管理者が画面から設定する。行がなくなったチャンネルは、録るのをやめ、録ったチャンクも破棄する。
CREATE TABLE timeshift_channels (
  service_id bigint PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  -- どれだけ過去まで遡れるようにするか。範囲は 10 分から 24 時間。
  retention_seconds integer NOT NULL CHECK (retention_seconds BETWEEN 600 AND 86400),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
  -- ライブ視聴している間だけ、neko が足した行かどうか (#1408)。管理の画面には出さず、視聴が終わったら neko が消す。
  while_watching boolean NOT NULL DEFAULT false
);

-- ライブ視聴しているサービスと、視聴が続いているとみなす期限 (設計書 5.7、#1408)。tenban が視聴の間に延ばし、neko が読む。誰が見ているかは持たない。
CREATE TABLE timeshift_watches (
  service_id bigint PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  watching_until timestamptz NOT NULL
);

-- 配信を今流しているサービスと、流している tenban (設計書 5.7、#2664)。行のある間だけ、視聴している間だけ録るタイムシフトの優先度を視聴と同じにする。
-- tenban が、配信を流している間に期限を延ばし、配信が終わったら消す。同じサービスをほかの tenban が流していても消さないよう、tenban ごとに行を持つ。
-- holder は、tenban のプロセスが起動のたびに決める乱数で、誰が見ているかは持たない。tenban が落ちて消せなかった行は、期限が過ぎたら neko が消す。
CREATE TABLE timeshift_viewers (
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  holder uuid NOT NULL,
  active_until timestamptz NOT NULL,
  PRIMARY KEY (service_id, holder)
);

-- タイムシフトの担当 (設計書 5.7)。recording_assignments と同じ仕組みで、neko がチューナーの空きを見て行を書き、mikan が行をロックして取り、リースを延長しながら録る。
-- 録画と違って終わりがないので、行は予約ではなくサービスに紐づく。録るのをやめるときは、neko が行を消す。
CREATE TABLE timeshift_assignments (
  id uuid PRIMARY KEY,
  service_id bigint NOT NULL UNIQUE REFERENCES services (id) ON DELETE CASCADE,
  -- チューナーサーバーに渡す優先度 (設計書 1.6)。録画にも視聴にも譲るので低くする。
  priority integer NOT NULL,
  -- 状態は、mikan を待つ (waiting)、録っている (recording)、引き継ぎ待ち (handover)、終わった (finished) のどれか。
  state text NOT NULL CHECK (state IN ('waiting', 'recording', 'handover', 'finished')),
  -- mikan が取るたびに上げる世代番号。古い mikan は、リースを延長できないだけでは書き込みをやめず、延長で世代番号が進んでいた (ほかの mikan が取った) と分かったらやめる (設計書 1.5)。
  generation bigint NOT NULL,
  -- 担当の mikan のインスタンスと、リースの期限。誰も取っていなければ NULL。
  holder uuid,
  lease_expires_at timestamptz,
  -- ストリームを開いた mikan の世代番号。引き継ぎ待ちの古い mikan は、これが自分の世代より進んだら、ストリームを閉じる (設計書 5.4)。
  stream_generation bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- タイムシフトで録ったチャンク (設計書 5.7)。mikan が一定の長さで区切って書いたファイルを、1 行ずつ記録する。
-- ended_at が NULL のチャンクは、書いている途中。破棄のジョブは、保持時間を過ぎたものか、チャンネルの設定がなくなったものを消す。
CREATE TABLE timeshift_chunks (
  id uuid PRIMARY KEY,
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  -- タイムシフト用のディレクトリからの相対パス。
  path text NOT NULL UNIQUE,
  size bigint NOT NULL,
  started_at timestamptz NOT NULL,
  ended_at timestamptz,
  created_at timestamptz NOT NULL
);
CREATE INDEX timeshift_chunks_service_started_at_idx ON timeshift_chunks (service_id, started_at);

-- タイムシフトのチャンクから取り出した ARIB 字幕の文 (設計書 5.7、#3277)。チャンクを破棄すると、一緒に消える。
-- cues は、recording_arib_captions と同じく {startMs, endMs, text} の配列で、時刻はチャンクの始まりからの時間。
-- 字幕のないチャンクも、取り出したことが分かるよう、空の配列で行を残す。
CREATE TABLE timeshift_arib_captions (
  chunk_id uuid PRIMARY KEY REFERENCES timeshift_chunks (id) ON DELETE CASCADE,
  extracted_at timestamptz NOT NULL,
  cues jsonb NOT NULL,
  -- scenes_matched_at は、字幕キーワード (設計書 6.6、#3277) と照合した字幕の extracted_at。extracted_at と違えば、今の字幕はまだ照合していない。
  scenes_matched_at timestamptz NULL
);

-- まだ字幕キーワードと照合していない字幕を検索するのに使う。
CREATE INDEX timeshift_arib_captions_scenes_unmatched_idx ON timeshift_arib_captions (chunk_id) WHERE scenes_matched_at IS DISTINCT FROM extracted_at;

-- ユーザーが登録した、字幕に出たら知りたい語 (設計書 6.6、#3277)。本人にだけ見せる。
CREATE TABLE caption_keywords (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  text text NOT NULL,
  -- text を正規表現 (RE2) として扱うかどうか。
  regexp boolean NOT NULL,
  case_sensitive boolean NOT NULL,
  -- 対象のサービス。空なら、すべてのサービス。
  service_ids bigint[] NOT NULL,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL
);

-- ユーザーごとに、作った順に引くのに使う。
CREATE INDEX caption_keywords_user_id_created_at_idx ON caption_keywords (user_id, created_at, id);

-- 字幕キーワードに一致した字幕の場面 (設計書 6.6、#3277)。録画かタイムシフトのチャンクのどちらかに属し、消すと一緒に消える。
CREATE TABLE caption_scenes (
  id uuid PRIMARY KEY,
  keyword_id uuid NOT NULL REFERENCES caption_keywords (id) ON DELETE CASCADE,
  recording_id uuid REFERENCES recordings (id) ON DELETE CASCADE,
  chunk_id uuid REFERENCES timeshift_chunks (id) ON DELETE CASCADE,
  -- 字幕の種類。放送の ARIB 字幕 (arib) か、録画の音声から自動生成した字幕 (auto)。
  source text NOT NULL CHECK (source IN ('arib', 'auto')),
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  -- 字幕を出す区間の始まりと終わりの、放送の時刻。
  from_at timestamptz NOT NULL,
  to_at timestamptz NOT NULL,
  text text NOT NULL,
  -- 前後の字幕の文。なければ空。
  text_before text NOT NULL,
  text_after text NOT NULL,
  created_at timestamptz NOT NULL,
  CHECK (num_nonnulls(recording_id, chunk_id) = 1)
);

-- 字幕キーワードごとに、放送の新しい順に引くのに使う。
CREATE INDEX caption_scenes_keyword_id_from_at_idx ON caption_scenes (keyword_id, from_at DESC, id DESC);
-- 録画とチャンクを消すときと、照合し直して置き換えるときに検索するのに使う。
CREATE INDEX caption_scenes_recording_id_idx ON caption_scenes (recording_id) WHERE recording_id IS NOT NULL;
CREATE INDEX caption_scenes_chunk_id_idx ON caption_scenes (chunk_id) WHERE chunk_id IS NOT NULL;

-- 破棄したタイムシフトのチャンクが録っていた範囲 (設計書 5.7)。破棄のジョブが、チャンクを消すときに記録する。
-- 再生の時間は途切れた区間を含めないので、起点より後のチャンクを破棄した後も、残ったチャンクの位置をずらさずに求めるのに使う。
CREATE TABLE timeshift_pruned_chunks (
  id uuid PRIMARY KEY,
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  started_at timestamptz NOT NULL,
  ended_at timestamptz NOT NULL,
  -- 手前のチャンクからの途切れと、次のチャンクまでの途切れを、再生の時間に残していたか。残していれば、破棄した後の位置にも
  -- 途切れの長さを含める (#3417)。始まりの順に破棄するとは限らないので、両側を記録し、どちらかのチャンクの記録にあれば残していたとみなす。
  gap_before_kept boolean NOT NULL DEFAULT false,
  gap_after_kept boolean NOT NULL DEFAULT false
);
CREATE INDEX timeshift_pruned_chunks_service_ended_at_idx ON timeshift_pruned_chunks (service_id, ended_at);

-- タイムシフトで録っている間の、放送中の番組の履歴 (設計書 5.7)。チャンクの時間軸に番組名を重ねて見せるのに使う。
-- 番組の変わり目を mikan が記録するので、ended_at が NULL の行が、今放送中の番組。
CREATE TABLE timeshift_programs (
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  started_at timestamptz NOT NULL,
  event_id bigint NOT NULL,
  name text NOT NULL,
  ended_at timestamptz,
  PRIMARY KEY (service_id, started_at)
);

-- タイムシフトのバッファから録画に昇格している、放送の終わった番組 (#1057、設計書 5.7)。nekonote のジョブが出力し終えたら消す。
-- 行のある間は、破棄のジョブが、from_at から to_at までと重なるチャンクを消さない。neko も、録画中のまま残った録画として失敗にしない。
CREATE TABLE timeshift_promotions (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  -- 出力する範囲。番組の始まりから終わりに、前後のマージンを足したもの。
  from_at timestamptz NOT NULL,
  to_at timestamptz NOT NULL,
  -- 昇格したユーザー。完了の通知を届ける。ユーザーを消したら NULL にし、全員に届ける。
  created_by uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at timestamptz NOT NULL,
  -- 同じ番組を二重に昇格しない。
  UNIQUE (service_id, from_at)
);

-- しょぼいカレンダーのタイトルの一覧 (設計書 3.8)。しょぼいカレンダーで見つからない番組の番組名を解析し、作品名から TID を検索するのに使う。
-- nekonote のジョブが 1 日ごとに、前に取り込んでから更新されたタイトルを取り込む。
CREATE TABLE syobocal_titles (
  tid integer PRIMARY KEY,
  title text NOT NULL,
  -- 作品名を検索するキー。NFKC で正規化し、空白を除き、小文字にしたもの。
  title_key text NOT NULL,
  last_update timestamptz
);
CREATE INDEX syobocal_titles_title_key_idx ON syobocal_titles (title_key);

-- 番組名の作品名と、作品 (TID) と話数のずれの対応 (設計書 3.8)。しょぼいカレンダーで結びついた番組の番組名から作り、
-- しょぼいカレンダーで引けない番組 (アニメ専門チャンネルのリピート放送など) の番組名を解析するときに、TID と話数を決めるのに使う。
-- nekonote が、番組の結びつきを確定させるたびに、残っている番組から作り直す。
CREATE TABLE anime_title_aliases (
  -- 番組名から読んだ作品名のキー (syobocal_titles の title_key と同じ正規化)。
  title_key text NOT NULL,
  syobocal_tid integer NOT NULL,
  -- しょぼいカレンダーの話数から、番組名の話数を引いたもの。局が通しの話数で書く作品では 0 でない。
  count_offset double precision NOT NULL,
  PRIMARY KEY (title_key, syobocal_tid, count_offset)
);

-- アニメの番組と作品の結びつき (設計書 3.8)。saya-definitions から取り込んだ、放送のサービスと、
-- しょぼいカレンダーのチャンネル (ChID)、Annict のチャンネルの対応。nekonote のジョブが 1 日ごとに取り込み直す。
-- saya-definitions は地上波のネットワーク ID を持たない (地域で違う) ので、地上波の行は network_id を 0 にし、
-- 種別とサービス ID で照合する。BS と CS は、ネットワーク ID とサービス ID で照合する。
CREATE TABLE anime_channel_definitions (
  channel_type text NOT NULL,
  network_id bigint NOT NULL,
  sid bigint NOT NULL,
  -- saya-definitions のチャンネルの名前。画面で、対応のソースを示すのに使う。
  name text NOT NULL,
  syobocal_channel_id integer,
  annict_channel_id integer,
  -- ニコニコ実況のチャンネルの番号 (nicojkId)。別の放送の過去ログを取得するのに使う (#1361)。対応がなければ NULL。
  jikkyo_channel_id integer,
  PRIMARY KEY (channel_type, network_id, sid)
);

-- 管理者が画面で上書きした、サービスとしょぼいカレンダーの ChID、Annict のチャンネルの対応 (設計書 3.8)。
-- 項目ごとに上書きし、NULL の項目は取り込んだ対応を使う。取り込み直しても消さない。
CREATE TABLE anime_channel_overrides (
  service_id bigint PRIMARY KEY REFERENCES services (id) ON DELETE CASCADE,
  syobocal_channel_id integer CHECK (syobocal_channel_id > 0),
  annict_channel_id integer CHECK (annict_channel_id > 0),
  updated_at timestamptz NOT NULL,
  CHECK (syobocal_channel_id IS NOT NULL OR annict_channel_id IS NOT NULL)
);

-- しょぼいカレンダーの TID と、Annict、AniList、MyAnimeList の作品 ID の対応 (設計書 3.8)。
-- 1 つの TID に複数の作品が対応することがある (分割された作品など) ので、TID ごとに並びの番号 (position) を振る。
-- 取り込み元ごとに行を持ち、取り込み直すときは、その取り込み元の行だけを入れ替える。
-- 取り込み元は、Annict の API から自前で作った対応 (annict。#1223) と arm。TID ごとに、annict の行があれば arm の行は使わない。
CREATE TABLE anime_works (
  source text NOT NULL CHECK (source IN ('annict', 'arm')),
  syobocal_tid integer NOT NULL,
  position smallint NOT NULL,
  annict_work_id integer,
  anilist_id integer,
  mal_id integer,
  PRIMARY KEY (source, syobocal_tid, position)
);
CREATE INDEX anime_works_syobocal_tid_idx ON anime_works (syobocal_tid);
-- 見たいリストの作品 (#928) から、TID を検索するのに使う。
CREATE INDEX anime_works_annict_work_id_idx ON anime_works (annict_work_id) WHERE annict_work_id IS NOT NULL;
CREATE INDEX anime_works_anilist_id_idx ON anime_works (anilist_id) WHERE anilist_id IS NOT NULL;

-- 連携先の情報を取り込んだ様子 (設計書 3.8)。取り込み元ごとに 1 行。管理者の画面に出す。
CREATE TABLE anime_imports (
  source text PRIMARY KEY CHECK (source IN ('saya_definitions', 'arm', 'syobocal_titles', 'annict_works')),
  -- 最後に取り込んだ内容の ETag。変わっていなければ、取り込み元は 304 を返し、読み直さない。
  etag text,
  -- 最後に問い合わせた日時。1 日ごとの取り込みは、これから決める。
  checked_at timestamptz NOT NULL,
  -- 最後に取り込めた日時と、そのときの件数。一度も取り込めていなければ NULL と 0。
  imported_at timestamptz,
  item_count integer NOT NULL,
  -- 最後の問い合わせが失敗した理由。成功したら NULL に戻す。
  error text
);

-- しょぼいカレンダーの放送時間データ (ProgLookup の ProgItem) のキャッシュ (設計書 3.8)。
-- 番組ごとではなく、ChID と期間ごとにまとめて引いたものを、PID ごとに持つ。放送時間は、db.php が返した StTime と EdTime のまま持つ。
CREATE TABLE syobocal_programs (
  pid integer PRIMARY KEY,
  tid integer NOT NULL,
  channel_id integer NOT NULL,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  -- StOffset (秒)。繰り下げなどで、いつもの放送時間からずれた長さ。start_at と end_at には、すでに入っているので足さない。
  offset_seconds integer NOT NULL,
  -- 話数。話数のない放送 (特番など) では空。
  count text NOT NULL,
  -- 放送時間データのサブタイトル (複数話の放送では "#1～#2" の形) と、タイトルのサブタイトルのテーブルから検索したサブタイトル。
  sub_title text NOT NULL,
  st_sub_title text NOT NULL,
  flag integer NOT NULL,
  deleted boolean NOT NULL,
  fetched_at timestamptz NOT NULL
);
CREATE INDEX syobocal_programs_channel_id_start_at_idx ON syobocal_programs (channel_id, start_at);
CREATE INDEX syobocal_programs_end_at_idx ON syobocal_programs (end_at);

-- 録画に結びついた作品の、ほかの放送の放送時間データ (#1361、設計書 3.8)。別の放送の実況の過去ログを取得するのに使う。
-- syobocal_programs は放送の 2 日後に消すが、録画は何か月後にも再生するので、別に持つ。話数のない放送は持たない。
CREATE TABLE anime_episode_broadcasts (
  pid integer PRIMARY KEY,
  tid integer NOT NULL,
  channel_id integer NOT NULL,
  start_at timestamptz NOT NULL,
  end_at timestamptz NOT NULL,
  -- StOffset (秒)。繰り下げなどで、いつもの放送時間からずれた長さ。start_at と end_at には、すでに入っているので足さない。
  offset_seconds integer NOT NULL,
  episode_count double precision NOT NULL
);
CREATE INDEX anime_episode_broadcasts_tid_episode_count_idx ON anime_episode_broadcasts (tid, episode_count);

-- 録画に対応する NICOLOG のコメントのファイル (#1363、設計書 7.4)。見つからなければ path を NULL にして、確認した日時を残す。
CREATE TABLE recording_nicolog_files (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  path text,
  checked_at timestamptz NOT NULL
);

-- TID ごとに、最後にほかの放送を引いた日時 (#1361)。
CREATE TABLE anime_title_broadcast_lookups (
  tid integer PRIMARY KEY,
  fetched_at timestamptz NOT NULL
);

-- ChID と日 (日本時間) ごとに、最後にしょぼいカレンダーの放送時間データを引いた日時 (設計書 3.8)。キャッシュが古いかを決めるのに使う。
CREATE TABLE syobocal_lookups (
  channel_id integer NOT NULL,
  -- 日本時間の日の始まり。
  day_start timestamptz NOT NULL,
  fetched_at timestamptz NOT NULL,
  PRIMARY KEY (channel_id, day_start)
);

-- 番組を照合した記録 (設計書 3.8)。どのエピソードにも結びつかなかった番組も、照合したことを残す。
-- programs の主キーの EID は使い回され、番組はアーカイブへも移るので、programs とは別に、サービスと開始時刻で持つ。
-- アーカイブへ移す処理には手を入れずに、過去の番組の結びつきも残る。
CREATE TABLE program_anime_matches (
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  start_at timestamptz NOT NULL,
  -- 照合したときの番組のイベント ID。放送時間が変わった番組の、前の結びつきを消すのに使う。
  event_id bigint NOT NULL,
  matched_at timestamptz NOT NULL,
  -- 放送が終わった後に照合し直し、結びつきを確定させた日時。確定させた番組は、それからは照合し直さない。
  finalized_at timestamptz,
  PRIMARY KEY (service_id, start_at)
);
CREATE INDEX program_anime_matches_service_id_event_id_idx ON program_anime_matches (service_id, event_id);

-- 番組に結びついたエピソード (設計書 3.8)。2 話連続の放送のように、1 つの番組が複数のエピソードに結びつくので、番組とエピソードは 1 対多にする。
-- Annict や AniList の作品 ID は持たず、TID から作品 ID の対応 (anime_works) を検索する。arm が後から直っても、過去の番組まで直る。
CREATE TABLE program_anime_episodes (
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  -- 番組の中での並びの番号。放送の順に 0 から振る。
  position smallint NOT NULL,
  -- 結びつけたソース。syobocal はしょぼいカレンダーの放送時間データ、title は番組名の解析。
  source text NOT NULL CHECK (source IN ('syobocal', 'title')),
  syobocal_tid integer,
  syobocal_pid integer,
  -- 話数の範囲。1 話だけなら同じ値。話数のない放送 (特番など) では NULL。
  count_start double precision,
  count_end double precision,
  subtitle text,
  -- しょぼいカレンダーの [新] と [終] のマーク。
  is_first boolean NOT NULL,
  is_last boolean NOT NULL,
  -- 再放送かどうか (#1233)。しょぼいカレンダーの Flag の再放送のマーク (8) か、番組名の解析では番組名の [再] のマークから読む。
  is_rerun boolean NOT NULL DEFAULT false,
  PRIMARY KEY (service_id, start_at, position),
  FOREIGN KEY (service_id, start_at) REFERENCES program_anime_matches (service_id, start_at) ON DELETE CASCADE
);
-- 見たいリストの候補と視聴管理の画面 (#928、#1231) で、作品 (TID) の番組を検索する。
CREATE INDEX program_anime_episodes_syobocal_tid_idx ON program_anime_episodes (syobocal_tid) WHERE (syobocal_tid IS NOT NULL);

-- 番組の照合が読み終えた、EPG の変更の記録 (epg_changes) のバージョン (設計書 3.8)。1 行だけ持つ。
CREATE TABLE anime_match_cursor (
  id smallint PRIMARY KEY CHECK (id = 1),
  epg_version bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 録画にコピーした、番組の結びつき (設計書 3.8)。解像度と同じく (設計書 3.3)、録画を始めたときの番組の結びつきをコピーする。
-- EPGStation からインポートした録画は、nekonote のジョブが、サービスと開始時刻から照合して書く。行があれば、照合したかコピーしたことを表す。
CREATE TABLE recording_anime_matches (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  matched_at timestamptz NOT NULL
);

-- 録画に結びついたエピソード (設計書 3.8)。カラムは program_anime_episodes と同じ。
CREATE TABLE recording_anime_episodes (
  recording_id uuid NOT NULL REFERENCES recording_anime_matches (recording_id) ON DELETE CASCADE,
  position smallint NOT NULL,
  source text NOT NULL CHECK (source IN ('syobocal', 'title')),
  syobocal_tid integer,
  syobocal_pid integer,
  count_start double precision,
  count_end double precision,
  subtitle text,
  is_first boolean NOT NULL,
  is_last boolean NOT NULL,
  is_rerun boolean NOT NULL DEFAULT false,
  PRIMARY KEY (recording_id, position)
);
-- 視聴管理の画面 (#1231) で、作品 (TID) の録画を検索する。
CREATE INDEX recording_anime_episodes_syobocal_tid_idx ON recording_anime_episodes (syobocal_tid) WHERE (syobocal_tid IS NOT NULL);

-- ライブラリのファイル (設計書 5.8) の放送の、番組の結びつき (#2930)。ファイルを開いて見た区間を送ったとき、番組の結びつきがなければ、
-- nekonote のジョブが、ファイルの放送のサービスと開始時刻で照合して書く。行があれば、照合したことを表す。
-- ライブラリのファイルは DB に行を持たないので、放送 (サービスと開始時刻) で指す。同じ放送のファイルが複数あっても、照合は 1 回で済む。
-- 番組の結びつき (program_anime_matches) と違い、番組表と過去の番組から番組が消えても残す。古い放送のファイルを開くたびに照合し直さないためである。
-- Kotatsu のサービスがない局 (引っ越す前の地域の局など) のファイルもあるので、サービスは参照しない (サービス ID は network_id * 100000 + sid)。
CREATE TABLE library_anime_matches (
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  matched_at timestamptz NOT NULL,
  PRIMARY KEY (service_id, start_at)
);

-- ライブラリのファイルの放送に結びついたエピソード (#2930)。カラムは program_anime_episodes と同じ。
CREATE TABLE library_anime_episodes (
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  position smallint NOT NULL,
  source text NOT NULL CHECK (source IN ('syobocal', 'title')),
  syobocal_tid integer,
  syobocal_pid integer,
  count_start double precision,
  count_end double precision,
  subtitle text,
  is_first boolean NOT NULL,
  is_last boolean NOT NULL,
  is_rerun boolean NOT NULL DEFAULT false,
  PRIMARY KEY (service_id, start_at, position),
  FOREIGN KEY (service_id, start_at) REFERENCES library_anime_matches (service_id, start_at) ON DELETE CASCADE
);

-- 管理者が Annict と AniList に登録したアプリ (#927)。利用者は、このアプリで認可して、見たアニメを記録させる。
-- クライアントシークレットは、アプリの秘密キーで暗号化する (設計書 8.4)。行がなければ、その記録先には繋げない。
CREATE TABLE anime_record_apps (
  destination text PRIMARY KEY CHECK (destination IN ('annict', 'anilist')),
  client_id text NOT NULL,
  client_secret_encrypted bytea NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 作品 ID の対応を自前で作るのに使う、管理者が設定した Annict のアクセストークン (#1223)。1 行だけ持つ。
-- 記録先のアプリのクライアントシークレットと同じく、アプリの秘密キーで暗号化する (設計書 8.4)。行がなければ、自前の対応は作らない。
CREATE TABLE anime_import_tokens (
  id smallint PRIMARY KEY CHECK (id = 1),
  annict_token_encrypted bytea NOT NULL,
  updated_at timestamptz NOT NULL
);

-- Annict の API から取り込んだ作品 (#1223)。作品 ID の対応 (anime_works の annict) の元にする。
-- 取得したデータは外に出さない (Annict の API 利用規約 第6条、第7条)。
CREATE TABLE annict_works (
  annict_id integer PRIMARY KEY,
  syobocal_tid integer,
  mal_anime_id integer,
  -- MyAnimeList の ID から、AniList の API で引いた AniList の ID。引いていないか、見つからなければ NULL。
  anilist_id integer,
  -- AniList の ID を最後に引いた日時。引き直す時期を決めるのに使う。
  anilist_checked_at timestamptz,
  fetched_at timestamptz NOT NULL
);
CREATE INDEX annict_works_anilist_checked_at_idx ON annict_works (anilist_checked_at NULLS FIRST) WHERE mal_anime_id IS NOT NULL;

-- Annict の作品の取り込みの進み具合 (#1223)。1 行だけ持つ。
-- 今期と来期の作品は 1 日ごとに、すべての作品は、1 回に少しずつページをたどって取り込み、終えたら間を空けて始め直す。
CREATE TABLE annict_work_sync (
  id smallint PRIMARY KEY CHECK (id = 1),
  -- 今期と来期の作品を最後に取り込んだ日時。
  seasonal_at timestamptz,
  -- すべての作品をたどる途中の cursor。たどっていなければ NULL。
  full_cursor text,
  -- すべての作品を最後にたどり終えた日時。
  full_completed_at timestamptz
);

-- 記録先への認可の途中の状態 (#927)。認可を始めたセッションのまま戻ってきたことを確認するため、セッションを持つ。
-- state は、SHA-256 だけを持つ。戻ってきたら、引くと同時に消す。
CREATE TABLE anime_record_authorizations (
  id uuid PRIMARY KEY,
  state_hash bytea NOT NULL UNIQUE,
  session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  destination text NOT NULL CHECK (destination IN ('annict', 'anilist')),
  code_verifier text NOT NULL,
  -- 記録先に渡したリダイレクト URI。トークンと引き換えるときに、同じ値を渡す。
  redirect_uri text NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);
CREATE INDEX anime_record_authorizations_expires_at_idx ON anime_record_authorizations (expires_at);

-- ユーザーごとの、記録先との連携 (#927)。アクセストークンは、アプリの秘密キーで暗号化する (設計書 8.4)。
CREATE TABLE anime_record_connections (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  destination text NOT NULL CHECK (destination IN ('annict', 'anilist')),
  access_token_encrypted bytea NOT NULL,
  -- 記録先のアカウントの名前。設定の画面に、どのアカウントと連携したかを出す。
  account_name text NOT NULL,
  connected_at timestamptz NOT NULL,
  -- 見たいリストを取り込んだ様子 (#928)。最後に問い合わせた日時、最後に取り込めた日時、最後の問い合わせが失敗した理由。
  -- 一度も問い合わせていなければ NULL。取り込めたら、理由を NULL に戻す。
  wishlist_checked_at timestamptz,
  wishlist_imported_at timestamptz,
  wishlist_error text,
  -- 取り込めなかった見たいリストを、問い合わせ直す日時。記録先が 429 で Retry-After を返したら、その長さ (1 時間まで) だけ待つ。
  wishlist_retry_at timestamptz,
  PRIMARY KEY (user_id, destination)
);

-- ユーザーごとの、記録の設定 (#927)。行がなければ既定値を使う。
CREATE TABLE anime_record_settings (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  -- 番組の長さのうち、何 % を見たら記録するか。
  threshold_percent smallint NOT NULL DEFAULT 20 CHECK (threshold_percent BETWEEN 1 AND 100),
  -- 作品の状態を変えるかどうか。第 1 話 ([新]) を見たら「見てる」、最終話 ([終]) 以外を見たら「見てる」、最終話を見たら「見た」にする。
  watching_on_first boolean NOT NULL DEFAULT false,
  watching_on_episode boolean NOT NULL DEFAULT false,
  watched_on_last boolean NOT NULL DEFAULT false,
  -- 見たいリストの作品の放送を、視聴予約で通知するかどうか (#1234)。
  notify_wishlist boolean NOT NULL DEFAULT false,
  updated_at timestamptz NOT NULL
);

-- ユーザーが番組を見た区間 (#927)。プレイヤーが送った、実際に再生した放送の時刻の区間を、番組ごとに重ねずにまとめる。
-- 番組は、program_anime_episodes と同じく、サービスと開始時刻で指す。ライブ視聴と録画の再生で見た区間は、同じ行にまとめる。
CREATE TABLE anime_watch_progress (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  -- 見た区間。[[始まりの UNIX ミリ秒, 終わりの UNIX ミリ秒], ...] の形で、重ならないよう始まりの順に並べる。
  played jsonb NOT NULL,
  -- 見た区間の長さの合計 (ミリ秒)。
  played_ms bigint NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, service_id, start_at)
);
CREATE INDEX anime_watch_progress_updated_at_idx ON anime_watch_progress (updated_at);

-- 記録先に送る、1 話ごとの記録 (#927)。同じユーザー、番組、エピソード、記録先の組は 1 回だけ記録する。
-- 送れたら recorded にし、見直しても送り直さない。送れなければ、River の再試行で送り直し、諦めたら failed にする。
CREATE TABLE anime_records (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- 見た番組。番組によらず、視聴管理の画面から手で記録したエピソード (#1232) では、service_id を 0 に、start_at を記録を頼んだ日時にする。
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  destination text NOT NULL CHECK (destination IN ('annict', 'anilist')),
  syobocal_tid integer NOT NULL,
  -- 話数。話数のない放送 (劇場版など) では NULL。
  episode_number double precision,
  subtitle text,
  is_first boolean NOT NULL,
  is_last boolean NOT NULL,
  -- 通知に出す番組名。
  program_name text NOT NULL,
  state text NOT NULL CHECK (state IN ('pending', 'recorded', 'failed')),
  -- 記録した作品かエピソードの、記録先のページ。
  url text,
  -- 記録できなかった理由。
  error text,
  -- 結果をまだ通知していないか (#3295)。結果を書いた後に通知を書けなかったら、次の試行で通知する。
  unnotified boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  UNIQUE NULLS NOT DISTINCT (user_id, service_id, start_at, destination, syobocal_tid, episode_number)
);

-- 見たいリストの Annict の作品の、高画質の画像 (#1315、設計書 3.8)。MyAnimeList の作品 ID ごとに、ユーザーをまたいで持つ。
-- AniList の coverImage.extraLarge を先に取得し、AniList にない作品は Jikan (MyAnimeList の非公式 API) で取得する。
CREATE TABLE anime_artworks (
  mal_id integer PRIMARY KEY,
  -- 画像の URL。どちらにもなければ NULL にし、引き直す時期まで問い合わせない。
  image_url text,
  fetched_at timestamptz NOT NULL
);

-- ユーザーが Annict と AniList で「見たい」「見てる」にした作品 (#928)。記録先との連携 (#927) のトークンで、nekonote のジョブが取り込む。
-- 作品は、記録先の作品 ID だけを持ち、TID は使うときに作品 ID の対応 (anime_works) から引く。arm が後から直っても、候補まで直る。
-- 取り込み直すときは、ユーザーと記録先の行をすべて入れ替える。連携を外すと、行も消える。
CREATE TABLE anime_wishlist_entries (
  user_id uuid NOT NULL,
  destination text NOT NULL,
  -- 記録先の作品 ID。Annict の作品 ID か、AniList の ID。
  work_id integer NOT NULL,
  -- 見たい (wanna_watch。AniList の PLANNING) か、見てる (watching。AniList の CURRENT)。
  status text NOT NULL CHECK (status IN ('wanna_watch', 'watching')),
  -- 記録先の作品名。候補の見出しと、作るルールの名前に使う。
  title text NOT NULL,
  -- 次に見るエピソード (#1230)。Annict の nextEpisode から取り込む。AniList はエピソードを持たないので、どれも NULL。
  -- next_episode_id は、Annict のエピソードのグローバル ID (createRecord に渡すもの)。
  next_episode_id text,
  next_episode_number integer,
  next_episode_number_text text,
  next_episode_title text,
  -- 見終えた話数 (#1230)。AniList は progress を、Annict は次に見るエピソードの話数の 1 つ前を持つ。分からなければ NULL。
  -- 取り込みの間に kotatsu が記録を送れたら、その話数まで進める。
  progress integer CHECK (progress >= 0),
  -- 作品の全話数。分からなければ NULL。
  episodes_count integer,
  -- 作品の放送の時期。Annict の AUTUMN と AniList の FALL は、どちらも autumn にする。
  season_year integer,
  season_name text CHECK (season_name IN ('winter', 'spring', 'summer', 'autumn')),
  -- 作品の画像の URL。Annict の recommendedImageUrl か、AniList の coverImage.large。
  image_url text,
  fetched_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, destination, work_id),
  FOREIGN KEY (user_id, destination) REFERENCES anime_record_connections (user_id, destination) ON DELETE CASCADE
);

-- ユーザーがフォローしている人の、作品 (TID) の視聴状況を、記録先に問い合わせた様子 (#1372)。
-- 画面を開いたときに問い合わせ、短い間だけ持つ。連携を外すと一緒に消える。
CREATE TABLE anime_following_fetches (
  user_id uuid NOT NULL,
  destination text NOT NULL,
  syobocal_tid integer NOT NULL,
  -- 最後に問い合わせた日時と、最後に取り込めた日時。一度も取り込めていなければ、fetched_at は NULL。
  checked_at timestamptz NOT NULL,
  fetched_at timestamptz,
  -- 最後の問い合わせが失敗した理由と、問い合わせ直す日時。取り込めたら NULL に戻す。
  error text,
  retry_at timestamptz,
  PRIMARY KEY (user_id, destination, syobocal_tid),
  FOREIGN KEY (user_id, destination) REFERENCES anime_record_connections (user_id, destination) ON DELETE CASCADE
);

-- ユーザーがフォローしている人の、作品 (TID) の視聴状況 (#1372)。問い合わせるたびに入れ替える。
CREATE TABLE anime_following_viewings (
  user_id uuid NOT NULL,
  destination text NOT NULL,
  syobocal_tid integer NOT NULL,
  -- 記録先でのユーザー名。記録先の中で一意。
  username text NOT NULL,
  -- 画面に出す名前。
  name text NOT NULL,
  -- 記録先が示したアバターの URL。tenban がプロキシする。
  avatar_url text,
  status text NOT NULL CHECK (status IN ('watched', 'watching', 'repeating', 'on_hold', 'stop_watching', 'wanna_watch')),
  -- 見終えた話数、全話数、10 点満点のスコア、メモ。AniList だけが持つ。
  progress integer,
  episodes_count integer,
  score double precision,
  notes text,
  PRIMARY KEY (user_id, destination, syobocal_tid, username),
  FOREIGN KEY (user_id, destination, syobocal_tid) REFERENCES anime_following_fetches (user_id, destination, syobocal_tid) ON DELETE CASCADE
);

-- ユーザーがフォローしている人が、記録先で「見てる」にした作品 (#1968)。見たいリストの取り込みと一緒に、記録先ごとに入れ替える。
-- フォロー関係は本人のトークンで取得するものなので、ユーザーごとに持ち、ほかのユーザーには見せない (#1372 と同じ)。
CREATE TABLE anime_following_watching (
  user_id uuid NOT NULL,
  destination text NOT NULL,
  -- フォローしている人の、記録先でのユーザー名。記録先の中で一意。
  username text NOT NULL,
  -- 画面に出す名前と、記録先が示したアバターの URL (tenban がプロキシする)。
  name text NOT NULL,
  avatar_url text,
  -- 記録先の作品 ID (Annict の作品 ID か、AniList の ID) と作品名。
  work_id integer NOT NULL,
  title text NOT NULL,
  fetched_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, destination, username, work_id),
  FOREIGN KEY (user_id, destination) REFERENCES anime_record_connections (user_id, destination) ON DELETE CASCADE
);

-- 外部との通信の、1 時間ごとの集計 (#1369、設計書 11.8)。URL のパスやヘッダー、ユーザー、番組は持たない。
CREATE TABLE network_activity (
  -- 通信した時間帯の始まり。
  hour timestamptz NOT NULL,
  -- 通信の目的。固定の種類 (netactivity.Purpose)。
  purpose text NOT NULL,
  -- 接続先のホスト名。視聴の内容や設定の内容が分かるものは空にする。
  host text NOT NULL,
  -- きっかけ (SCHEDULED か USER)。
  initiator text NOT NULL,
  success boolean NOT NULL,
  count bigint NOT NULL,
  sent_bytes bigint NOT NULL,
  received_bytes bigint NOT NULL,
  PRIMARY KEY (hour, purpose, host, initiator, success)
);

-- 動いている録画の後処理のジョブ (River の river_job.id) の進み具合 (#1511、設計書 6.1)。ジョブの画面 (/admin/jobs) に出す。
-- River のテーブルは River が作るので、外部キーは張らない。画面は、動いているジョブの、同じ試行の行だけを出す。
-- 終えたジョブの行は、後のジョブが書き始めるときに、古くなったものをまとめて消す。
CREATE TABLE job_progress (
  job_id bigint PRIMARY KEY,
  -- 書いた試行 (river_job.attempt)。再試行したら、0 から書き直す。
  attempt integer NOT NULL,
  -- 0 から 1 の割合。
  ratio double precision NOT NULL CHECK (ratio >= 0 AND ratio <= 1),
  -- 残り時間 (ミリ秒)。NULL なら不明。
  remaining_ms bigint CHECK (remaining_ms >= 0),
  updated_at timestamptz NOT NULL
);

-- EDCB の NetworkTV の ID (#1533、設計書 3.1)。ID は EpgTimerSrv 全体で 1 つの名前空間で、持ち主の概念がないので、
-- 設定した範囲 (tuner.edcb.network_tv_id_start と _count) から、Kotatsu の中で割り当てる。
-- 1 つの ID を、2 つまでのインスタンスが持ち (edcb_network_tv_holders)、同じ TS を受け取る (#1850)。最後の持ち主が去ったら閉じる。
-- 持ち主が止まって閉じられなかった ID は、neko が NWTV_ID_CLOSE を送ってから消す。
CREATE TABLE edcb_network_tvs (
  id integer PRIMARY KEY CHECK (id > 0),
  -- 開いたサービス。同じサービスを開くインスタンスが、この ID に加わるのに使う。
  network_id integer NOT NULL,
  service_id integer NOT NULL,
  acquired_at timestamptz NOT NULL,
  -- 最後の持ち主が外れた時刻。止まるインスタンスは、ほかのインスタンスが加われるよう、閉じずに外れる。持ち主が加われば NULL に戻す。
  released_at timestamptz,
  -- 閉じ始めた時刻。閉じ始めた ID には加わらない。閉じ終えたら行を消す。
  closing_at timestamptz
);

-- EDCB の NetworkTV の ID の持ち主 (#1850)。持ち主は、ID を開いて TS を受け取っているインスタンス (instances.id)。
CREATE TABLE edcb_network_tv_holders (
  network_tv_id integer NOT NULL REFERENCES edcb_network_tvs (id) ON DELETE CASCADE,
  instance_id uuid NOT NULL,
  acquired_at timestamptz NOT NULL,
  PRIMARY KEY (network_tv_id, instance_id)
);

-- TMDB の作品の検索の結果 (#1651、設計書 3.9)。番組名から読んだ作品名ごとに持ち、同じ作品名で問い合わせ直さない。
-- TMDB の利用規約は、取得した情報を 6 か月を超えて持つことを禁じているので、引いてから 180 日たった行は消す。
CREATE TABLE tmdb_searches (
  -- 問い合わせた作品名 (NFKC で正規化したもの)。
  query text PRIMARY KEY,
  -- 検索の結果の作品。[{"id": 1, "name": "", "originalName": "", "firstAirDate": "2026-10-04", "genreIds": [18]}] の形。
  results jsonb NOT NULL,
  fetched_at timestamptz NOT NULL
);

-- TMDB の作品 (TV) の名前とシーズンの一覧 (#1651、設計書 3.9)。引いてから 180 日たった行は消す。
CREATE TABLE tmdb_series (
  id integer PRIMARY KEY CHECK (id > 0),
  name text NOT NULL,
  original_name text NOT NULL,
  first_air_date date,
  -- シーズンの一覧。[{"seasonNumber": 1, "airDate": "2026-10-04", "episodeCount": 10}] の形。
  seasons jsonb NOT NULL,
  fetched_at timestamptz NOT NULL
);

-- TMDB のシーズンのエピソードの一覧 (#1651、設計書 3.9)。引いてから 180 日たった行は消す。
CREATE TABLE tmdb_seasons (
  series_id integer NOT NULL,
  season_number integer NOT NULL CHECK (season_number >= 0),
  -- エピソードの一覧。[{"episodeNumber": 1, "airDate": "2026-10-04", "name": ""}] の形。
  episodes jsonb NOT NULL,
  fetched_at timestamptz NOT NULL,
  PRIMARY KEY (series_id, season_number)
);

-- ドラマの番組と、TMDB の作品とエピソードの結びつき (#1651、設計書 3.9)。アニメの結びつき (program_anime_matches) と同じく、
-- programs の主キーの EID は使い回されるので、サービスと開始時刻で持ち、アーカイブへ移した番組の結びつきも残す。
-- どの作品にも結びつかなかった番組の行も残し、照合したことを表す。持つのは TMDB の ID と番号だけで、名前はキャッシュから引く。
CREATE TABLE program_drama_matches (
  service_id bigint NOT NULL REFERENCES services (id) ON DELETE CASCADE,
  start_at timestamptz NOT NULL,
  -- 照合したときの番組のイベント ID。放送時間が変わった番組の、前の結びつきを消すのに使う。
  event_id bigint NOT NULL,
  -- 番組名から読んだ作品名のキー。管理者の上書き (drama_title_overrides) を検索するのに使う。
  title_key text NOT NULL,
  tmdb_series_id integer CHECK (tmdb_series_id > 0),
  season_number integer CHECK (season_number >= 0),
  episode_number integer CHECK (episode_number > 0),
  -- 作品を決めたソース。search は TMDB の検索、override は管理者の上書き。作品に結びつかなければ NULL。
  series_source text CHECK (series_source IN ('search', 'override')),
  -- エピソードを決めたソース。air_date は TMDB のエピソードの放送日、title は番組名の話数。エピソードを決められなければ NULL。
  episode_source text CHECK (episode_source IN ('air_date', 'title')),
  matched_at timestamptz NOT NULL,
  -- 放送が終わった後に照合し直し、結びつきを確定させた日時。確定させた番組は、それからは照合し直さない。
  finalized_at timestamptz,
  PRIMARY KEY (service_id, start_at),
  CHECK ((tmdb_series_id IS NULL) = (series_source IS NULL)),
  CHECK ((episode_number IS NULL) = (episode_source IS NULL)),
  CHECK (episode_number IS NULL OR (tmdb_series_id IS NOT NULL AND season_number IS NOT NULL))
);
CREATE INDEX program_drama_matches_service_id_event_id_idx ON program_drama_matches (service_id, event_id);
CREATE INDEX program_drama_matches_title_key_idx ON program_drama_matches (title_key);
-- ドラマの視聴管理の画面 (#1652) で、作品の番組を検索する。
CREATE INDEX program_drama_matches_tmdb_series_id_idx ON program_drama_matches (tmdb_series_id) WHERE (tmdb_series_id IS NOT NULL);

-- ドラマの番組の照合が読み終えた、EPG の変更の記録 (epg_changes) のバージョン (設計書 3.9)。1 行だけ持つ。
CREATE TABLE drama_match_cursor (
  id smallint PRIMARY KEY CHECK (id = 1),
  epg_version bigint NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 録画にコピーした、番組と TMDB の作品とエピソードの結びつき (#1651、設計書 3.9)。アニメと同じく、録画を始めたときの番組の結びつきをコピーし、
-- 放送が終わるまでに照合し直したらコピーし直す。番組がアーカイブから消えても、録画の結びつきは残る。カラムは program_drama_matches と同じ。
CREATE TABLE recording_drama_matches (
  recording_id uuid PRIMARY KEY REFERENCES recordings (id) ON DELETE CASCADE,
  tmdb_series_id integer CHECK (tmdb_series_id > 0),
  season_number integer CHECK (season_number >= 0),
  episode_number integer CHECK (episode_number > 0),
  series_source text CHECK (series_source IN ('search', 'override')),
  episode_source text CHECK (episode_source IN ('air_date', 'title')),
  matched_at timestamptz NOT NULL,
  CHECK ((tmdb_series_id IS NULL) = (series_source IS NULL)),
  CHECK ((episode_number IS NULL) = (episode_source IS NULL)),
  CHECK (episode_number IS NULL OR (tmdb_series_id IS NOT NULL AND season_number IS NOT NULL))
);
-- ドラマの視聴管理の画面 (#1652) で、作品の録画を検索する。
CREATE INDEX recording_drama_matches_tmdb_series_id_idx ON recording_drama_matches (tmdb_series_id) WHERE (tmdb_series_id IS NOT NULL);

-- 管理者が連携の画面で入れた、TMDB の API の読み取りアクセストークン (#1651、設計書 3.9)。1 行だけ持つ。
-- Annict のトークン (anime_import_tokens) と同じく、アプリの秘密キーで暗号化する (設計書 8.4)。行がなければ、TMDB に問い合わせない。
CREATE TABLE tmdb_tokens (
  id smallint PRIMARY KEY CHECK (id = 1),
  token_encrypted bytea NOT NULL,
  updated_at timestamptz NOT NULL
);

-- 管理者が、番組名から読んだ作品名ごとに決めた TMDB の作品 (#1651、設計書 3.9)。検索で誤った作品に結びついたときに直す。
-- tmdb_series_id が NULL なら、その作品名の番組を、どの作品にも結びつけない。
CREATE TABLE drama_title_overrides (
  title_key text PRIMARY KEY CHECK (title_key <> ''),
  tmdb_series_id integer CHECK (tmdb_series_id > 0),
  updated_at timestamptz NOT NULL
);

-- 管理者が連携の画面で登録した、Google の OAuth クライアント (#1902)。1 行だけ持つ。リダイレクト URI (/internal/auth/google/callback) は、
-- Google の連携で共有する。クライアントシークレットは、アプリの秘密キーで暗号化する (設計書 8.4)。
CREATE TABLE google_apps (
  id smallint PRIMARY KEY CHECK (id = 1),
  client_id text NOT NULL,
  client_secret_encrypted bytea NOT NULL,
  updated_at timestamptz NOT NULL
);

-- Google の認可の途中の状態 (#1902)。state の SHA-256 で引き、戻ってきたら引くと同時に消す。purpose は、何のための連携か。
CREATE TABLE google_authorizations (
  id uuid PRIMARY KEY,
  state_hash bytea NOT NULL UNIQUE,
  session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  purpose text NOT NULL CHECK (purpose IN ('drive')),
  code_verifier text NOT NULL,
  -- Google に渡したリダイレクト URI。トークンと引き換えるときに、同じ値を渡す。
  redirect_uri text NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);
CREATE INDEX google_authorizations_expires_at_idx ON google_authorizations (expires_at);

-- ライブラリとして読む Google Drive の接続 (#1902、設計書 5.8)。サーバーに 1 つ (管理者のアカウント) だけ持つ。
-- リフレッシュトークンは、アプリの秘密キーで暗号化する (設計書 8.4)。アクセストークンは、各ロールが手元で作り直し、保存しない。
CREATE TABLE google_drive_connections (
  id smallint PRIMARY KEY CHECK (id = 1),
  refresh_token_encrypted bytea NOT NULL,
  -- 接続した Google のアカウント (メールアドレス)。連携の画面に、どのアカウントと接続したかを出す。
  account_name text NOT NULL,
  connected_at timestamptz NOT NULL,
  -- リフレッシュトークンが使えなくなった (取り消された、期限が切れたなど) 日時。接続し直すまで、Drive を読まない。
  revoked_at timestamptz
);

-- 管理者が、Google Drive のうちライブラリとして見せると選んだフォルダ (#1902)。選んだフォルダごとに、ライブラリが 1 つある。
-- 1 つも選んでいなければ、ライブラリに Google Drive を出さない。接続を外すか、別のアカウントで接続し直すと消す。
CREATE TABLE google_drive_folders (
  folder_id text PRIMARY KEY CHECK (folder_id <> ''),
  -- ライブラリの名前。保存先プールの ID と同じ規則 (英小文字、数字、-、_) にする。管理者が選ぶときに決め、後で変えられる。
  library_name text NOT NULL UNIQUE CHECK (library_name ~ '^[a-z0-9][a-z0-9_-]{0,62}$'),
  -- フォルダのある共有ドライブの ID。マイドライブなら空。探す範囲を共有ドライブに絞るのに使う。
  drive_id text NOT NULL,
  -- 選んだときのフォルダの名前。連携の画面に出す。
  name text NOT NULL,
  added_at timestamptz NOT NULL
);

-- ユーザーが「見ている」「見たい」にした TMDB の作品 (#1652、設計書 3.9)。ドラマの視聴管理の画面 (/drama) に並べる。
-- アニメの見たいリストは Annict と AniList から取り込むが、ドラマには同じソースがないので、Kotatsu の中に持つ。
-- TMDB の利用規約に合わせ、作品の ID だけを持ち、名前は TMDB のキャッシュ (tmdb_series) から引く。
CREATE TABLE drama_watchlist_entries (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  tmdb_series_id integer NOT NULL CHECK (tmdb_series_id > 0),
  -- 見ている (watching) か、見たい (wanna_watch) か、見た (completed) か。見た作品は視聴管理の画面に並べない。
  -- 見ている作品は、最後のシーズンの最後のエピソードまで見たら、見た作品にする。
  status text NOT NULL CHECK (status IN ('watching', 'wanna_watch', 'completed')),
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, tmdb_series_id)
);
CREATE INDEX drama_watchlist_entries_tmdb_series_id_idx ON drama_watchlist_entries (tmdb_series_id);

-- ユーザーが見た TMDB のエピソード (#1652、設計書 3.9)。同じユーザーとエピソードは 1 行だけ持つ。
-- プレイヤーで見た割合 (アニメの記録と同じ判定) から作るか (playback)、番組や録画の詳細、視聴管理の画面から手で付ける (manual)。
-- 見た区間 (anime_watch_progress) は 90 日で消すが、見たエピソードは、ユーザーが取り消すまで残す。
CREATE TABLE drama_watched_episodes (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  tmdb_series_id integer NOT NULL CHECK (tmdb_series_id > 0),
  season_number integer NOT NULL CHECK (season_number >= 0),
  episode_number integer NOT NULL CHECK (episode_number > 0),
  source text NOT NULL CHECK (source IN ('playback', 'manual')),
  watched_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, tmdb_series_id, season_number, episode_number)
);
CREATE INDEX drama_watched_episodes_tmdb_series_id_idx ON drama_watched_episodes (tmdb_series_id, season_number);

-- 管理者が Simkl に登録したアプリ (#1649、設計書 3.9)。利用者は、このアプリで認可して、見たドラマを記録させる。
-- クライアントシークレットは、アプリの秘密キーで暗号化する (設計書 8.4)。行がなければ、その記録先には繋げない。
CREATE TABLE drama_record_apps (
  destination text PRIMARY KEY CHECK (destination IN ('simkl')),
  client_id text NOT NULL,
  client_secret_encrypted bytea NOT NULL,
  updated_at timestamptz NOT NULL
);

-- ドラマの記録先への認可の途中の状態 (#1649)。アニメの記録 (anime_record_authorizations) と同じく、セッションを持ち、
-- state は SHA-256 だけを持つ。戻ってきたら、引くと同時に消す。
CREATE TABLE drama_record_authorizations (
  id uuid PRIMARY KEY,
  state_hash bytea NOT NULL UNIQUE,
  session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  destination text NOT NULL CHECK (destination IN ('simkl')),
  code_verifier text NOT NULL,
  -- 記録先に渡したリダイレクト URI。トークンと引き換えるときに、同じ値を渡す。
  redirect_uri text NOT NULL,
  created_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL
);
CREATE INDEX drama_record_authorizations_expires_at_idx ON drama_record_authorizations (expires_at);

-- ユーザーごとの、ドラマの記録先との連携 (#1649)。トークンは、アプリの秘密キーで暗号化する (設計書 8.4)。
-- Simkl のアクセストークンは 7 日で切れるので、更新のトークンと、アクセストークンの期限も持つ。
CREATE TABLE drama_record_connections (
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  destination text NOT NULL CHECK (destination IN ('simkl')),
  access_token_encrypted bytea NOT NULL,
  refresh_token_encrypted bytea NOT NULL,
  access_token_expires_at timestamptz NOT NULL,
  -- 記録先のアカウントの名前。設定の画面に、どのアカウントと連携したかを出す。
  account_name text NOT NULL,
  connected_at timestamptz NOT NULL,
  -- 更新のトークンが拒否されたかどうか。拒否されたら、記録も取り込みもせず、連携し直すよう画面で案内する。
  reauthorization_required boolean NOT NULL DEFAULT false,
  -- ウォッチリストを取り込んだ様子。最後に取り込めたときの /sync/activities の all と tv_shows.removed_from_list を、
  -- Simkl が返した文字列のまま持つ。次の取り込みで、変わったかを比較し、date_from に渡す。一度も取り込めていなければ NULL。
  watchlist_activity text,
  watchlist_removed_activity text,
  -- 最後に問い合わせた日時、最後に取り込めた日時、最後の問い合わせが失敗した理由、問い合わせ直す日時。
  watchlist_checked_at timestamptz,
  watchlist_imported_at timestamptz,
  watchlist_error text,
  watchlist_retry_at timestamptz,
  -- アクセストークンを更新しているプロセスが、いつまで更新を任されているか。更新していなければ NULL。
  -- Simkl への問い合わせを待つ間に行をロックし続けないよう、ロックの代わりに使う (#2320)。
  token_refresh_claimed_until timestamptz,
  PRIMARY KEY (user_id, destination)
);

-- ドラマの記録先に送る、1 話ごとの記録 (#1649)。アニメの記録 (anime_records) と同じく、同じユーザー、番組、エピソード、記録先の組は 1 回だけ記録する。
CREATE TABLE drama_records (
  id uuid PRIMARY KEY,
  user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  -- 見た番組。program_drama_matches と同じく、サービスと開始時刻で指す。
  service_id bigint NOT NULL,
  start_at timestamptz NOT NULL,
  destination text NOT NULL CHECK (destination IN ('simkl')),
  tmdb_series_id integer NOT NULL CHECK (tmdb_series_id > 0),
  season_number integer NOT NULL CHECK (season_number >= 0),
  episode_number integer NOT NULL CHECK (episode_number > 0),
  -- 通知に出す番組名。
  program_name text NOT NULL,
  -- 見たと判定した日時。記録先に、見た日時として送る。送り直しても変わらない。
  watched_at timestamptz NOT NULL,
  state text NOT NULL CHECK (state IN ('pending', 'recorded', 'failed')),
  -- 記録した作品の、記録先のページ。
  url text,
  -- 記録できなかった理由。
  error text,
  -- 結果をまだ通知していないか (#3295)。結果を書いた後に通知を書けなかったら、次の試行で通知する。
  unnotified boolean NOT NULL DEFAULT false,
  created_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL,
  UNIQUE (user_id, service_id, start_at, destination, tmdb_series_id, season_number, episode_number)
);

-- Simkl のウォッチリストの作品の、最後に読んだ状態 (#1649)。見ている作品 (drama_watchlist_entries) に足すかどうかを決めるのに使う。
-- Simkl で状態が変わったときだけ、見ている作品にコピーする。Kotatsu で外した作品を、Simkl で状態が変わるまで足し直さないため。
-- 番組か録画に結びついていない作品は、結びつくまでコピーしない (applied が false のまま残す)。
CREATE TABLE drama_watchlist_imports (
  user_id uuid NOT NULL,
  destination text NOT NULL CHECK (destination IN ('simkl')),
  tmdb_series_id integer NOT NULL CHECK (tmdb_series_id > 0),
  -- Simkl の作品 ID。消えた作品を見分けるのに使う。Kotatsu から記録して先に作った行では NULL。
  simkl_id bigint,
  -- Simkl のウォッチリストの状態。
  status text NOT NULL CHECK (status IN ('watching', 'plantowatch', 'hold', 'completed', 'dropped')),
  -- 見ている作品にコピーしたかどうか。
  applied boolean NOT NULL,
  updated_at timestamptz NOT NULL,
  PRIMARY KEY (user_id, destination, tmdb_series_id),
  FOREIGN KEY (user_id, destination) REFERENCES drama_record_connections (user_id, destination) ON DELETE CASCADE
);
CREATE INDEX drama_watchlist_imports_pending_idx ON drama_watchlist_imports (user_id, destination) WHERE NOT applied;

-- ユーザーごとの、見たドラマの記録の設定 (#1649)。行がなければ既定値を使う。
-- 見たアニメを記録する割合 (anime_record_settings) とは分ける。アニメの連携がなくても、ドラマの見たエピソードと Simkl への記録に効くため。
CREATE TABLE drama_record_settings (
  user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
  -- 番組の長さのうち、何 % を見たら、見たエピソードにするか。
  threshold_percent smallint NOT NULL DEFAULT 20 CHECK (threshold_percent BETWEEN 1 AND 100),
  updated_at timestamptz NOT NULL
);

-- 定期のバックアップの設定 (#1926、設計書 11.4)。1 行だけ持つ。行がないか、公開鍵がなければ、定期のバックアップをしない。
-- 出力先のディレクトリは、nekonote のファイルシステムのパスなので、設定ファイル (backup.dir) に置く (設計書 11.2)。
CREATE TABLE backup_settings (
  id smallint PRIMARY KEY CHECK (id = 1),
  -- 暗号化する age の公開鍵 (age1...)。どれか 1 つの秘密鍵で読める。公開鍵なので、暗号化せずに持つ。
  recipients text[] NOT NULL,
  -- バックアップを作成する間隔 (時間)。
  interval_hours integer NOT NULL CHECK (interval_hours BETWEEN 1 AND 720),
  -- 残す世代の数。作成し終えたら、これより古いファイルを消す。
  generations integer NOT NULL CHECK (generations BETWEEN 1 AND 365),
  updated_at timestamptz NOT NULL
);

-- バックアップの作成の結果 (#1926)。管理者の画面に、最後の結果を出す。古い行は、作成するたびに消し、最近のものだけを残す。
CREATE TABLE backup_runs (
  id uuid PRIMARY KEY,
  -- manual は管理者が画面から頼んだもの、schedule は定期のもの。
  trigger text NOT NULL CHECK (trigger IN ('schedule', 'manual')),
  started_at timestamptz NOT NULL,
  finished_at timestamptz NOT NULL,
  -- 作成したファイルの名前 (出力先のディレクトリの中) と大きさ (バイト)。失敗したら NULL。
  file_name text,
  size_bytes bigint CHECK (size_bytes >= 0),
  -- 失敗したときの理由。成功したら NULL。
  error text,
  CHECK ((error IS NULL) = (file_name IS NOT NULL))
);
CREATE INDEX backup_runs_started_at_idx ON backup_runs (started_at DESC);

-- 画面が使う GraphQL のクエリの、ID と本文の対応 (Persisted Queries、#2830、設計書 9.1)。
-- tenban が、起動するたびに、バイナリに埋め込んだ対応表を登録する。ローリング更新の間に、ほかのバージョンの画面が送る ID を、ここから探す。
CREATE TABLE persisted_queries (
  -- 本文の SHA-256 (16 進)。
  id text PRIMARY KEY,
  body text NOT NULL,
  -- この ID を最後に登録した時刻。どのホストの時計にも依らないよう、DB の時計で決める。
  registered_at timestamptz NOT NULL
);
