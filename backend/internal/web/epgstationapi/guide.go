package epgstationapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/query"
)

// typeBS4K は、EPGStation の v3 が足した放送波の種別。
const typeBS4K = "BS4K"

// broadcastTypes は、EPGStation の放送波の種別。config の broadcast に使う。
func broadcastTypes() []string {
	return []string{"GR", "BS", "CS", "SKY", typeBS4K}
}

// secondsLimit は、時刻をミリ秒でなく秒で渡されたとみなす上限。ミリ秒なら 1973 年より前になる値を、秒とみなす。
const secondsLimit = 100_000_000_000

// eventIDDigits は、番組 ID で、イベント ID に割く桁。Mirakurun の番組 ID (サービス ID × 100000 + イベント ID) と同じにする。
const eventIDDigits = 100000

var errInvalidTime = errors.New("startAt and endAt must be integers, startAt must be before endAt, and the range must be at most 8 days and 1 hour")

type configResponse struct {
	// Broadcast は、放送波の種別ごとに、サービスがあるかどうか。
	Broadcast map[string]bool `json:"broadcast"`
}

type channel struct {
	ID                 int64  `json:"id"`
	ServiceID          int64  `json:"serviceId"`
	NetworkID          int64  `json:"networkId"`
	Name               string `json:"name"`
	HalfWidthName      string `json:"halfWidthName"`
	HasLogoData        bool   `json:"hasLogoData"`
	ChannelType        string `json:"channelType"`
	Channel            string `json:"channel"`
	Type               int64  `json:"type"`
	RemoteControlKeyID *int64 `json:"remoteControlKeyId,omitempty"`
}

type genre struct {
	Lv1 int `json:"lv1"`
	Lv2 int `json:"lv2"`
	Un1 int `json:"un1"`
	Un2 int `json:"un2"`
}

type program struct {
	ID          int64   `json:"id"`
	EventID     int64   `json:"eventId"`
	ServiceID   int64   `json:"serviceId"`
	NetworkID   int64   `json:"networkId"`
	ChannelID   int64   `json:"channelId"`
	StartAt     int64   `json:"startAt"`
	EndAt       int64   `json:"endAt"`
	Duration    int64   `json:"duration"`
	IsFree      bool    `json:"isFree"`
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Extended    string  `json:"extended,omitempty"`
	Genres      []genre `json:"genres"`
	Genre1      *int    `json:"genre1,omitempty"`
	SubGenre1   *int    `json:"subGenre1,omitempty"`
}

type scheduleChannel struct {
	Channel  *channel   `json:"channel"`
	Programs []*program `json:"programs"`
}

// services は、番組表に出すサービスを、番組表の並び順で返す。非表示のサービスと、映像も音声も流さないサービスと、
// 上流から消えたサービス (#1973) は外す。
func (h *Handler) services(r *http.Request) ([]domain.Service, error) {
	rows, err := h.queries.ListGuideServices(r.Context(), query.ListGuideServicesParams{
		IncludeHidden: false, IncludeGone: false, MediaServiceTypes: domain.MediaServiceTypes(), IDs: []int64{}, Now: h.clock.Now(),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the services: %w", err)
	}

	return rows, nil
}

func channelOf(row *domain.Service) *channel {
	return &channel{
		ID: row.ID, ServiceID: row.Sid, NetworkID: row.NetworkID, Name: row.Name, HalfWidthName: halfWidth(row.Name),
		HasLogoData: row.LogoID != nil, ChannelType: row.ChannelType, Channel: row.Channel, Type: row.ServiceType,
		RemoteControlKeyID: row.RemoteControlKeyID,
	}
}

// Config は GET /api/config に答える。放送波の種別ごとに、サービスがあるかどうかを返す。
func (h *Handler) Config(w http.ResponseWriter, r *http.Request) {
	rows, err := h.services(r)
	if err != nil {
		h.fail(w, r, err)

		return
	}
	broadcast := make(map[string]bool, len(broadcastTypes()))
	for _, t := range broadcastTypes() {
		broadcast[t] = false
	}
	for _, row := range rows {
		if _, ok := broadcast[row.ChannelType]; ok {
			broadcast[row.ChannelType] = true
		}
	}
	h.writeJSON(w, r, &configResponse{Broadcast: broadcast})
}

// Channels は GET /api/channels に答える。
func (h *Handler) Channels(w http.ResponseWriter, r *http.Request) {
	rows, err := h.services(r)
	if err != nil {
		h.fail(w, r, err)

		return
	}
	channels := make([]*channel, 0, len(rows))
	for i := range rows {
		channels = append(channels, channelOf(&rows[i]))
	}
	h.writeJSON(w, r, channels)
}

// Schedules は GET /api/schedules に答える。startAt から endAt に重なる番組を、サービスごとに返す。
// GR、BS、CS、SKY に false を渡した種別のサービスは外す。BS4K のサービスは、BS4K に true を渡したときだけ返す。
// isFree が true なら無料の番組だけ、false なら有料の番組だけを返す。isHalfWidth が true なら、サービス名と番組名などを半角にする。
func (h *Handler) Schedules(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	from, errFrom := parseTime(values.Get("startAt"))
	to, errTo := parseTime(values.Get("endAt"))
	// 番組表の画面と同じく、一度に引ける時間帯の長さに上限を設ける。
	if errFrom != nil || errTo != nil || !from.Before(to) || to.Sub(from) > domain.MaxGuideRange {
		http.Error(w, errInvalidTime.Error(), http.StatusBadRequest)

		return
	}
	toHalfWidth := wantsHalfWidth(r)
	rows, err := h.services(r)
	if err != nil {
		h.fail(w, r, err)

		return
	}
	schedules := make([]*scheduleChannel, 0, len(rows))
	byService := make(map[int64]*scheduleChannel, len(rows))
	ids := make([]int64, 0, len(rows))
	for i := range rows {
		if !wantsType(values, rows[i].ChannelType) {
			continue
		}
		ch := channelOf(&rows[i])
		if toHalfWidth {
			ch.Name = ch.HalfWidthName
		}
		schedule := &scheduleChannel{Channel: ch, Programs: []*program{}}
		schedules = append(schedules, schedule)
		byService[rows[i].ID] = schedule
		ids = append(ids, rows[i].ID)
	}
	programs, err := h.queries.ListProgramsInRange(r.Context(), query.ListProgramsInRangeParams{ServiceIDs: ids, FromAt: from, ToAt: to, Now: h.clock.Now()})
	if err != nil {
		h.fail(w, r, fmt.Errorf("failed to list the programs: %w", err))

		return
	}
	onlyFree, onlyPaid := isTrue(values, "isFree"), values.Get("isFree") == "false"
	for i := range programs {
		if (onlyFree && !programs[i].IsFree) || (onlyPaid && programs[i].IsFree) {
			continue
		}
		schedule := byService[programs[i].ServiceID]
		p, err := programOf(&programs[i], schedule.Channel, toHalfWidth)
		if err != nil {
			h.fail(w, r, err)

			return
		}
		schedule.Programs = append(schedule.Programs, p)
	}
	h.writeJSON(w, r, schedules)
}

// wantsType は、schedules で、放送波の種別 channelType のサービスを求められたかどうかを返す。種別を渡さなければ、その種別も返す。
// EPGStation では、後から足した BS4K だけが省略でき、省略すると返さない。BS4K を知らないクライアントに合わせて、同じにする (#3350)。
func wantsType(values url.Values, channelType string) bool {
	if channelType == typeBS4K {
		return isTrue(values, channelType)
	}

	return values.Get(channelType) != "false"
}

func programOf(row *domain.Program, ch *channel, toHalfWidth bool) (*program, error) {
	var genres []*domain.Genre
	if err := json.Unmarshal(row.Genres, &genres); err != nil {
		return nil, fmt.Errorf("failed to decode the genres: %w", err)
	}
	var extended map[string]string
	if len(row.Extended) > 0 {
		if err := json.Unmarshal(row.Extended, &extended); err != nil {
			return nil, fmt.Errorf("failed to decode the extended description: %w", err)
		}
	}
	name, description := row.Name, row.Description
	if toHalfWidth {
		name, description = halfWidth(name), halfWidth(description)
	}
	p := &program{
		ID: row.ServiceID*eventIDDigits + row.EventID, EventID: row.EventID, ServiceID: ch.ServiceID, NetworkID: ch.NetworkID,
		ChannelID: row.ServiceID, StartAt: row.StartAt.UnixMilli(), EndAt: row.EndAt.UnixMilli(),
		Duration: row.EndAt.Sub(row.StartAt).Milliseconds(), IsFree: row.IsFree, Name: name, Description: description,
		Extended: extendedText(extended, toHalfWidth), Genres: genresOf(genres), Genre1: nil, SubGenre1: nil,
	}
	if len(genres) > 0 {
		p.Genre1, p.SubGenre1 = &genres[0].Lv1, &genres[0].Lv2
	}

	return p, nil
}

// extendedText は、番組の詳しい説明を、EPGStation と同じく、見出しと本文を 1 行ずつ交互に並べた文字列にする。
// 本文の改行は、行の交互が崩れないよう、空白に置き換える。DB の JSONB は見出しの順を残さないので、見出しの順に並べる。
func extendedText(extended map[string]string, toHalfWidth bool) string {
	lines := make([]string, 0, len(extended)*2)
	for _, heading := range slices.Sorted(maps.Keys(extended)) {
		lines = append(lines, oneLine(heading), oneLine(extended[heading]))
	}
	text := strings.Join(lines, "\n")
	if toHalfWidth {
		return halfWidth(text)
	}

	return text
}

// wantsHalfWidth は、isHalfWidth で、名前や説明を半角にするよう求められたかどうかを返す。
func wantsHalfWidth(r *http.Request) bool {
	return isTrue(r.URL.Query(), "isHalfWidth")
}

// isTrue は、真偽値の引数 name に true を渡されたかどうかを返す。
func isTrue(values url.Values, name string) bool {
	return values.Get(name) == "true"
}

// halfWidth は、全角の英数字と記号、全角の空白を、EPGStation の isHalfWidth と同じ対応で半角にする。カタカナは、そのまま残す。
// ARIB の囲み文字 (🈑 など) も残す。EPGStation は、既定の設定では、番組を取り込むときに [字] のような括弧の書き方に変えている。
// NFKC は囲み文字を中の文字に分解し、番組名に「字」などが混ざるので使わない。
func halfWidth(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '！' && r <= '～':
			return r - '！' + '!'
		case r == '　':
			return ' '
		case r == '〜':
			return '~'
		case r == '”':
			return '"'
		case r == '’':
			return '\''
		case r == '‘':
			return '`'
		case r == '￥':
			return '\\'
		default:
			return r
		}
	}, s)
}

// oneLine は、改行を空白に置き換える。ほかの空白 (全角の空白を含む) は、そのまま残す。
func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}

// parseTime は、UNIX 時刻を読む。EPGStation はミリ秒で受け取るが、秒で渡すクライアントもあるので、小さい値は秒とみなす。
func parseTime(s string) (time.Time, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}, errInvalidTime
	}
	if v < secondsLimit {
		return time.Unix(v, 0).UTC(), nil
	}

	return time.UnixMilli(v).UTC(), nil
}
