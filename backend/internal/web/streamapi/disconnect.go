package streamapi

import (
	"context"
	"errors"
	"net/http"
)

// disconnected は、err が、準備している間にクライアントが切断したためのものかを返す。切断と重なった、ほかの失敗では false にする。
func disconnected(r *http.Request, err error) bool {
	return errors.Is(r.Context().Err(), context.Canceled) && errors.Is(err, context.Canceled)
}
