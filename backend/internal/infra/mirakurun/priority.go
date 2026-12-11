package mirakurun

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
)

// priorityProbeUser は、優先度を変える API があるかを判定するときに、URL に入れる利用者の ID。GET で判定するので、Mahiron は利用者を探さない。
const priorityProbeUser = "kotatsu"

var _ tunerserver.PriorityChanger = new(Client)

// priorityPath は、チューナーの利用者 userID の優先度を変える API のパス。
func priorityPath(userID string) string {
	return "api/tuners/users/" + url.PathEscape(userID) + "/priority"
}

// hasPriorityChange は、開いているストリームの優先度を変える API (PUT /api/tuners/users/{id}/priority) を持つかを判定する (#2753)。
// Mahiron は、API を足した後もバージョンを上げずにイメージを公開することがあるので、バージョンでは判定しない。同じ URL に GET し、
// 405 (そのメソッドは受け付けない) が返れば、その URL があるので、持つとみなす。持たない Mahiron は 404 を返す。
// 要求を作れないか、届かなかったときは、持たないとみなす。この判定のために Mahiron の判定ごと失敗させ、ストリームを開けなくしないためである。
// 持たないとみなしても、優先度を変えるときにストリームを開き直すだけで済む。
func (c *Client) hasPriorityChange(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()

	req, err := c.newRequest(ctx, priorityPath(priorityProbeUser), nil)
	if err != nil {
		return false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodySize))
	_ = resp.Body.Close()

	return resp.StatusCode == http.StatusMethodNotAllowed
}

// ChangeStreamPriority は、チューナーの利用者 tunerUserID (ストリームの応答の X-Mirakurun-Tuner-User-ID) の優先度を、ストリームを開き直さずに
// priority に変える (#2753)。Mahiron の PUT /api/tuners/users/{id}/priority を使う。
// その API を持たないサーバーには送らず、tunerserver.ErrPriorityChangeUnsupported を返す。サーバーが利用者を知らなければ (404。ストリームが
// 終わっている)、受け付けなければ (405、501)、tunerserver.ErrPriorityChangeUnsupported を包んだエラーを返す。
func (c *Client) ChangeStreamPriority(ctx context.Context, tunerUserID string, priority int) error {
	if tunerUserID == "" {
		return tunerserver.ErrPriorityChangeUnsupported
	}
	server, err := c.Server(ctx)
	if err != nil {
		return err
	}
	if !server.PriorityChange {
		return tunerserver.ErrPriorityChangeUnsupported
	}

	ctx, cancel := context.WithTimeout(ctx, c.requestTimeout)
	defer cancel()

	body, err := json.Marshal(struct {
		Priority int `json:"priority"`
	}{Priority: priority})
	if err != nil {
		return fmt.Errorf("failed to encode the priority: %w", err)
	}
	req, err := c.newRequest(ctx, priorityPath(tunerUserID), nil)
	if err != nil {
		return err
	}
	req.Method = http.MethodPut
	req.Body = io.NopCloser(bytes.NewReader(body))
	req.ContentLength = int64(len(body))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to request %s %s: %w", req.Method, req.URL.Redacted(), err)
	}
	defer func() { _ = resp.Body.Close() }()

	return checkResponse(resp, priorityCause)
}

// priorityCause は、優先度を変えるときの状態の意味を返す。404 は利用者がいない (ストリームが終わった) こと、405 と 501 は API を持たないこと。
// どれも、開き直さずには変えられない。
func priorityCause(status int) error {
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return tunerserver.ErrPriorityChangeUnsupported
	default:
		return nil
	}
}
