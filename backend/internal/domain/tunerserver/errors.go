package tunerserver

import "errors"

// ErrRefused は、チューナーサーバーが応答したが、求めたものを返さなかったこと。
// ErrTunerUnavailable、ErrNotFound、ErrTuningFailed、ErrLogoUnavailable も、errors.Is でこれに当たる。
var ErrRefused = errors.New("the tuner server refused the request")

var (
	// ErrTunerUnavailable は、ストリームを開くのに、チューナーを確保できなかったこと。呼び出し側は再試行できる。
	ErrTunerUnavailable error = &refusal{msg: "no tuner is available"}
	// ErrNotFound は、求めたサービスかチャンネルが、チューナーサーバーにないこと。
	ErrNotFound error = &refusal{msg: "the tuner server has no such service or channel"}
	// ErrTuningFailed は、ストリームを開くのに、チューナーサーバーが選局かストリームの準備に失敗したこと (Mirakurun の 500、#1519)。
	// チューナーの空きがないこと (ErrTunerUnavailable) とは分ける。続けて選局できないチャンネルの判定に数えるため。
	ErrTuningFailed error = &refusal{msg: "the tuner server failed to tune"}
	// ErrLogoUnavailable は、サービスのロゴを、チューナーサーバーがまだ受信していないこと。
	ErrLogoUnavailable error = &refusal{msg: "the tuner server has not received the logo"}
)

// ErrClockUnavailable は、チューナーサーバーの時計を読めないこと。EDCB の CtrlCmd には、HTTP の Date ヘッダーに当たるものがない (#1532)。
var ErrClockUnavailable = errors.New("the tuner server does not tell its clock")

// ErrPriorityChangeUnsupported は、開いているストリームの優先度を、開き直さずには変えられないこと (#2753)。
// チューナーサーバーがその API を持たないか、ストリームがもう終わっている。呼び出し側は、新しい優先度でストリームを開き直す。
var ErrPriorityChangeUnsupported = errors.New("the tuner server cannot change the priority of an open stream")

// ErrTunerPreempted は、ストリームを受け取っている間に、チューナーサーバーのほかの利用者 (EDCB の予約) にチューナーを取られたこと (#1534)。
// 呼び出し側は、ストリームが途切れたときと同じく、つなぎ直せる。
var ErrTunerPreempted = errors.New("another user of the tuner server took the tuner")

var (
	// ErrStreamStalled は、ストリームが、接続を保ったまま、データを送らなくなったこと。
	ErrStreamStalled = errors.New("the tuner server stopped sending the stream")
	// ErrStreamOpenTimeout は、ストリームを開くときに、チューナーサーバーが上限の時間までに応答しなかったこと。
	ErrStreamOpenTimeout = errors.New("the tuner server did not respond to the stream request in time")
)

// refusal は、ErrRefused の一種であるエラー。
type refusal struct {
	msg string
}

var _ error = new(refusal)

func (e *refusal) Error() string {
	return e.msg
}

// Is は、ErrRefused に当たることを errors.Is に伝える。
func (e *refusal) Is(target error) bool {
	return target == ErrRefused
}
