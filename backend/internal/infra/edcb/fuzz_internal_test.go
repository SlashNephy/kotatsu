package edcb

import "testing"

// FuzzDecode は、EDCB の壊れた応答を読んでも、落ちたり、終わらなくなったりしないことを確認する。
func FuzzDecode(f *testing.F) {
	e := new(encoder)
	e.vector(2, func(e *encoder, _ int) {
		e.sized(func(e *encoder) {
			e.u32(1)
			e.str("番組")
			for _, v := range []uint16{2026, 1, 4, 1, 12, 30, 0, 0} {
				e.u16(v)
			}
		})
	})
	f.Add(e.buf)
	f.Add(make([]byte, 64))
	f.Fuzz(func(_ *testing.T, b []byte) {
		decodeServices(newDecoder(b))
		decodeEvent(newDecoder(b))
		decodeServiceEvents(newDecoder(b))
		decodeTunerReserves(newDecoder(b))
		decodeTunerProcesses(newDecoder(b))
		decodeNotification(newDecoder(b))
		decodeFiles(newDecoder(b))
		decodeAutoAdd(newDecoder(b))
		decodeReserve(newDecoder(b))
		decodeRecordedFile(newDecoder(b))
	})
}
