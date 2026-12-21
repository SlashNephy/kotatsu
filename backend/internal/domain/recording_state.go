package domain

//go:generate go tool go-enum --values --nocomments --sql

// RecordingState は、録画の状態 (設計書 5.5)。
//
// ENUM(recording, completed, completed_with_errors, partial, stopped, failed)
type RecordingState string

// FinishedRecordingState は、何か録れた録画を終えるときの状態を返す (設計書 5.5)。gaps は、途切れた区間があるかどうか、
// judgedDrops は、判定に数えるドロップ (映像と音声の PID のドロップ)。
func FinishedRecordingState(gaps bool, judgedDrops int64) RecordingState {
	switch {
	case gaps:
		return RecordingStatePartial
	case judgedDrops > 0:
		return RecordingStateCompletedWithErrors
	default:
		return RecordingStateCompleted
	}
}

// RejudgeRecordingState は、状態が current の録画を解析し直したときの状態を返す (設計書 5.5)。録画中、中止、失敗の録画は変えない。
// gaps は、解析で求めた、途切れた区間があるかどうか。求めなければ nil を渡し、録画を終えたときの判断を残す。
func RejudgeRecordingState(current RecordingState, gaps *bool, judgedDrops int64) RecordingState {
	switch current {
	case RecordingStateRecording, RecordingStateStopped, RecordingStateFailed:
		return current
	case RecordingStateCompleted, RecordingStateCompletedWithErrors, RecordingStatePartial:
	}
	interrupted := current == RecordingStatePartial
	if gaps != nil {
		interrupted = *gaps
	}

	return FinishedRecordingState(interrupted, judgedDrops)
}

// RecordingFailureReason は、録画に失敗した理由 (設計書 5.5)。
//
// ENUM(
// tuner_unavailable
// tuner_server_unreachable
// stream_interrupted
// storage_unavailable
// storage_full
// program_not_found
// cancelled // ユーザーが録画をやめたこと。今は、失敗ではなく中止 (RecordingStateStopped) にするので、書かない。古いバイナリが書いたものは、neko が中止に直す。
// recorder_unavailable // 録画を始める時刻に、割り振りを取る mikan がいなかったこと (#517)。
// tuner_preempted // 録画中に、チューナーサーバー (EDCB) の予約にチューナーを取られ、つなぎ直せなかったこと (#1534)。
// tuning_refused // チューナーサーバーが選局を拒否したこと (サービスかチャンネルがない 404 か、選局に失敗した 500、#1519)。
// )
type RecordingFailureReason string

// RecordingAssignmentState は、mikan への割り振りの状態 (recording_assignments.state と timeshift_assignments.state)。
//
// ENUM(
// waiting // まだ mikan が取っていない割り振り。
// recording // mikan が取って録画している割り振り。
// handover // 止まる mikan が、引き継ぎを待っている割り振り (設計書 5.4)。
// finished // 録画を終えた割り振り。
// )
type RecordingAssignmentState string
