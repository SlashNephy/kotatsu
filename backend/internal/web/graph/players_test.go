package graph_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/player"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const (
	registerPlayer   = `mutation($state: PlayerStateInput!) { registerPlayer(state: $state) { id current state { title paused } } }`
	updatePlayer     = `mutation($id: ID!, $state: PlayerStateInput!, $announce: Boolean!) { updatePlayer(id: $id, state: $state, announce: $announce) { id state { paused } } }`
	unregisterPlayer = `mutation($id: ID!) { unregisterPlayer(id: $id) }`
	sendCommand      = `mutation($id: ID!, $command: PlayerCommandInput!) { sendPlayerCommand(id: $id, command: $command) }`
	listPlayers      = `{ players { id current state { kind title paused volume audios { id label } } } }`
	varState         = "state"
	varCommand       = "command"
	varAnnounce      = "announce"
	livePlayerTitle  = "こたつのニュース"
	keyCommandType   = "type"
	keyVolume        = "volume"
	commandSeek      = "SEEK"
	commandOpen      = "OPEN"
	keyServiceID     = "serviceId"
	keyRecordingID   = "recordingId"
	commandSetVolume = "SET_VOLUME"
	varKey           = "key"
	retryKey         = "retry-key"
)

type playerItem struct {
	ID      string `json:"id"`
	Current bool   `json:"current"`
	State   struct {
		Kind   string  `json:"kind"`
		Title  string  `json:"title"`
		Paused bool    `json:"paused"`
		Volume float64 `json:"volume"`
		Audios []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"audios"`
	} `json:"state"`
}

func liveState(paused bool) map[string]any {
	return map[string]any{
		"kind": "LIVE", "target": graph.GlobalID("Service", "3273601024"), "title": livePlayerTitle, "paused": paused,
		keyVolume: 0.8, "muted": false, "audios": []map[string]any{{"id": "main", "label": "主音声"}}, "audio": "main",
		"dataBroadcast": false, "keyGroups": []string{},
	}
}

func (f *fixture) registerPlayer(t *testing.T) string {
	t.Helper()

	var got struct {
		RegisterPlayer playerItem `json:"registerPlayer"`
	}
	require.Empty(t, f.query(t, registerPlayer, map[string]any{varState: liveState(false)}, &got))
	assert.True(t, got.RegisterPlayer.Current)

	return got.RegisterPlayer.ID
}

func (f *fixture) players(t *testing.T) []playerItem {
	t.Helper()

	var got struct {
		Players []playerItem `json:"players"`
	}
	require.Empty(t, f.query(t, listPlayers, nil, &got))

	return got.Players
}

// TestPlayers は、プレイヤーを登録した端末と、同じユーザーのほかの端末だけが、プレイヤーを見られることを確認する (#459)。
func TestPlayers(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	playerID := f.registerPlayer(t)

	// 同じユーザーのほかの端末からは見えるが、自分の端末のものとはしない。
	device := f.withNewSession(t)
	listed := device.players(t)
	require.Len(t, listed, 1)
	assert.Equal(t, playerID, listed[0].ID)
	assert.False(t, listed[0].Current)
	assert.Equal(t, livePlayerTitle, listed[0].State.Title)
	assert.Equal(t, "主音声", listed[0].State.Audios[0].Label)
	assert.True(t, f.players(t)[0].Current)
	// ほかのユーザーには見えない。
	other := f.as(t, otherUser, domain.RoleMember)
	assert.Empty(t, other.players(t))

	// 状態を送れるのは、登録した端末だけ。
	vars := map[string]any{varID: playerID, varState: liveState(true), varAnnounce: true}
	assert.Equal(t, []string{codeNotFound}, device.query(t, updatePlayer, vars, nil))
	require.Empty(t, f.query(t, updatePlayer, vars, nil))
	assert.True(t, device.players(t)[0].State.Paused)

	// 送られてこなくなったら、閉じたとみなす。スリープから戻ったときのように、また送れば、一覧に戻る。
	f.clock.Advance(player.ExpireAfter + time.Second)
	assert.Empty(t, device.players(t))
	require.Empty(t, f.query(t, updatePlayer, vars, nil))
	assert.Len(t, device.players(t), 1)
	// 閉じたとみなしたプレイヤーは、次にどれかのプレイヤーを登録したときに消すので、もう送れない。
	f.clock.Advance(player.ExpireAfter + time.Second)
	again := f.registerPlayer(t)
	assert.Equal(t, []string{codeNotFound}, f.query(t, updatePlayer, vars, nil))

	// 取り消せるのも、登録した端末だけ。
	assert.Equal(t, []string{codeNotFound}, device.query(t, unregisterPlayer, map[string]any{varID: again}, nil))
	require.Empty(t, f.query(t, unregisterPlayer, map[string]any{varID: again}, nil))
	assert.Empty(t, device.players(t))
}

// TestPlayerRegisterRetry は、同じセッションが同じ key で登録をやり直したら、先に登録したプレイヤーを返し、
// 一覧に重ねて出さないことを確認する (#2332)。最初の応答だけが失われたときに、画面は同じ key でやり直す。
func TestPlayerRegisterRetry(t *testing.T) {
	t.Parallel()

	const registerWithKey = `mutation($state: PlayerStateInput!, $key: String) { registerPlayer(state: $state, key: $key) { id state { paused } } }`
	type register struct {
		session int
		key     any
		paused  bool
	}
	tests := []struct {
		name      string
		registers []register
		// same は、2 回目の登録が 1 回目と同じプレイヤーを返すかどうか。
		same bool
	}{
		{
			name:      "同じセッションと同じ key なら、同じプレイヤーの状態を書き直す",
			registers: []register{{session: 0, key: retryKey}, {session: 0, key: retryKey, paused: true}},
			same:      true,
		},
		{
			name:      "key がなければ、別のプレイヤーとして登録する",
			registers: []register{{session: 0, key: nil}, {session: 0, key: nil, paused: true}},
		},
		{
			name:      "同じセッションでも、key が違えば、別のプレイヤーとして登録する",
			registers: []register{{session: 0, key: "tab-1"}, {session: 0, key: "tab-2", paused: true}},
		},
		{
			name:      "同じ key でも、セッションが違えば、別のプレイヤーとして登録する",
			registers: []register{{session: 0, key: retryKey}, {session: 1, key: retryKey, paused: true}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			sessions := []*fixture{f, f.withNewSession(t)}
			ids := make([]string, 0, len(tt.registers))
			for _, r := range tt.registers {
				var got struct {
					RegisterPlayer playerItem `json:"registerPlayer"`
				}
				vars := map[string]any{varState: liveState(r.paused), varKey: r.key}
				require.Empty(t, sessions[r.session].query(t, registerWithKey, vars, &got))
				assert.Equal(t, r.paused, got.RegisterPlayer.State.Paused)
				ids = append(ids, got.RegisterPlayer.ID)
			}

			listed := f.withNewSession(t).players(t)
			if tt.same {
				assert.Equal(t, ids[0], ids[1])
				require.Len(t, listed, 1)
				assert.True(t, listed[0].State.Paused)
			} else {
				assert.NotEqual(t, ids[0], ids[1])
				assert.Len(t, listed, 2)
			}
		})
	}

	// key が長すぎれば拒否する。
	f := newFixture(t, nil)
	vars := map[string]any{varState: liveState(false), varKey: strings.Repeat("a", 257)}
	assert.Equal(t, []string{codeBadUserInput}, f.query(t, registerWithKey, vars, nil))
}

// TestPlayerRejectsInvalidInput は、大きすぎる状態と、要る値のない操作を拒否することを確認する。
func TestPlayerRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	playerID := f.registerPlayer(t)

	tooLoud := liveState(false)
	tooLoud[keyVolume] = 3
	negative := liveState(false)
	negative[keyVolume] = -0.1
	tooMany := liveState(false)
	keyGroups := make([]string, 9)
	for i := range keyGroups {
		keyGroups[i] = "basic"
	}
	tooMany["keyGroups"] = keyGroups
	for _, state := range []map[string]any{tooLoud, negative, tooMany} {
		assert.Equal(t, []string{codeBadUserInput}, f.query(t, registerPlayer, map[string]any{varState: state}, nil))
	}

	tests := []struct {
		name    string
		command map[string]any
	}{
		{name: "位置のないシーク", command: map[string]any{keyCommandType: commandSeek}},
		{name: "負の位置", command: map[string]any{keyCommandType: commandSeek, "position": -1}},
		{name: "大きすぎる音量", command: map[string]any{keyCommandType: commandSetVolume, keyVolume: 2.5}},
		{name: "負の音量", command: map[string]any{keyCommandType: commandSetVolume, keyVolume: -0.1}},
		{name: "音声のない切り替え", command: map[string]any{keyCommandType: "SELECT_AUDIO"}},
		{name: "値のないミュート", command: map[string]any{keyCommandType: "SET_MUTED"}},
		{name: "キーのない押下", command: map[string]any{keyCommandType: "PRESS_KEY"}},
		{name: "開くもののない OPEN", command: map[string]any{keyCommandType: commandOpen}},
		{name: "サービスと録画の両方を開く", command: map[string]any{
			keyCommandType: commandOpen, keyServiceID: graph.GlobalID("Service", "3273601024"), keyRecordingID: graph.GlobalID("Recording", id.New().String()),
		}},
		{name: "サービスの ID でない", command: map[string]any{keyCommandType: commandOpen, keyServiceID: graph.GlobalID("Recording", id.New().String())}},
	}
	for _, tt := range tests {
		assert.Equal(t, []string{codeBadUserInput}, f.query(t, sendCommand, map[string]any{varID: playerID, varCommand: tt.command}, nil), tt.name)
	}
}

// TestPlayerCommands は、同じユーザーのほかの端末から送った操作が、届いた順に、操作される端末にだけ届くことを確認する。
func TestPlayerCommands(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	playerID := f.registerPlayer(t)
	// Web の画面と同じく after に 0 を渡す (設計書 7.7)。after がなければ、購読が受け付けられる前に送った操作は届かない。
	// SSE の購読は、応答のヘッダーが返った後にリゾルバーが動くので、ヘッダーを待っても、受け付けられたかは分からない (#849)。
	commands := f.subscribe(t, `subscription { playerCommands(id: "`+playerID+`", after: "0") { type position volume } }`)
	changes := f.subscribe(t, `subscription { playersChanged }`)
	assert.JSONEq(t, `{"playersChanged":1}`, string(next(t, changes)))

	remote := f.withNewSession(t)
	// ほかの端末のプレイヤーへの操作は、購読できない。
	denied := remote.subscribe(t, `subscription { playerCommands(id: "`+playerID+`") { type } }`)
	assert.Contains(t, string(next(t, denied)), codeNotFound)

	for _, command := range []map[string]any{
		{keyCommandType: "PAUSE"},
		{keyCommandType: commandSeek, "position": 120.5},
		{keyCommandType: commandSetVolume, keyVolume: 0.5},
	} {
		require.Empty(t, remote.query(t, sendCommand, map[string]any{varID: playerID, varCommand: command}, nil))
	}
	assert.JSONEq(t, `{"playerCommands":{"type":"PAUSE","position":null,"volume":null}}`, string(next(t, commands)))
	assert.JSONEq(t, `{"playerCommands":{"type":"SEEK","position":120.5,"volume":null}}`, string(next(t, commands)))
	assert.JSONEq(t, `{"playerCommands":{"type":"SET_VOLUME","position":null,"volume":0.5}}`, string(next(t, commands)))

	// 再生位置が進んだだけなら、一覧は読み直させない。状態が変わったときだけ通知する。
	require.Empty(t, f.query(t, updatePlayer, map[string]any{varID: playerID, varState: liveState(false), varAnnounce: false}, nil))
	require.Empty(t, f.query(t, updatePlayer, map[string]any{varID: playerID, varState: liveState(true), varAnnounce: true}, nil))
	assert.JSONEq(t, `{"playersChanged":2}`, string(next(t, changes)))

	// 取り消したら、ほかの端末に一覧を読み直させる。
	require.Empty(t, f.query(t, unregisterPlayer, map[string]any{varID: playerID}, nil))
	assert.JSONEq(t, `{"playersChanged":3}`, string(next(t, changes)))

	// ほかのユーザーは、操作を送れない。
	other := f.as(t, otherUser, domain.RoleMember)
	assert.Equal(t, []string{codeNotFound}, other.query(t, sendCommand, map[string]any{varID: playerID, varCommand: map[string]any{keyCommandType: "PLAY"}}, nil))
}

// TestPlayerCommandsReplay は、つなぎ直すときに、最後に受け取った操作より後に届いた操作を、すべての種類について取りこぼさないことを確認する。
func TestPlayerCommandsReplay(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	playerID := f.registerPlayer(t)
	remote := f.withNewSession(t)
	send := func(command map[string]any) {
		t.Helper()

		require.Empty(t, remote.query(t, sendCommand, map[string]any{varID: playerID, varCommand: command}, nil))
	}
	send(map[string]any{keyCommandType: "PLAY"})

	// 1 つめの操作を受け取った後に切れ、その間に操作が届いた。
	send(map[string]any{keyCommandType: "SELECT_AUDIO", "audio": "sub"})
	send(map[string]any{keyCommandType: "PRESS_KEY", varKey: "d"})
	send(map[string]any{keyCommandType: "STOP"})
	commands := f.subscribe(t, `subscription { playerCommands(id: "`+playerID+`", after: "1") { id type audio key } }`)
	assert.JSONEq(t, `{"playerCommands":{"id":"2","type":"SELECT_AUDIO","audio":"sub","key":null}}`, string(next(t, commands)))
	assert.JSONEq(t, `{"playerCommands":{"id":"3","type":"PRESS_KEY","audio":null,"key":"d"}}`, string(next(t, commands)))
	assert.JSONEq(t, `{"playerCommands":{"id":"4","type":"STOP","audio":null,"key":null}}`, string(next(t, commands)))

	// つないだ後に届いた操作も、続けて受け取る。
	send(map[string]any{keyCommandType: "SET_MUTED", "muted": true})
	assert.JSONEq(t, `{"playerCommands":{"id":"5","type":"SET_MUTED","audio":null,"key":null}}`, string(next(t, commands)))
}

// TestPlayerCommandOpen は、ほかの端末のプレイヤーに、サービスか録画を開かせる操作が届くことを確認する (#802)。
func TestPlayerCommandOpen(t *testing.T) {
	t.Parallel()

	f := newFixtureWithChanges(t)
	playerID := f.registerPlayer(t)
	remote := f.withNewSession(t)
	commands := f.subscribe(t, `subscription { playerCommands(id: "`+playerID+`", after: "0") { type serviceId recordingId } }`)
	serviceID := graph.GlobalID("Service", "3273601024")
	recordingID := graph.GlobalID("Recording", id.New().String())
	tests := []struct {
		name    string
		command map[string]any
		want    string
	}{
		{
			name:    "サービス",
			command: map[string]any{keyCommandType: commandOpen, keyServiceID: serviceID},
			want:    `{"playerCommands":{"type":"OPEN","serviceId":"` + serviceID + `","recordingId":null}}`,
		},
		{
			name:    "録画",
			command: map[string]any{keyCommandType: commandOpen, keyRecordingID: recordingID},
			want:    `{"playerCommands":{"type":"OPEN","serviceId":null,"recordingId":"` + recordingID + `"}}`,
		},
	}
	// 操作は届いた順に読むので、サブテストは並べずに順に送る。
	for _, tt := range tests {
		require.Empty(t, remote.query(t, sendCommand, map[string]any{varID: playerID, varCommand: tt.command}, nil), tt.name)
		assert.JSONEq(t, tt.want, string(next(t, commands)), tt.name)
	}
}
