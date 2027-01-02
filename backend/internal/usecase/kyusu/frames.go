package kyusu

// FrameOutput は、インターレースの映像から、フレームをどう作って出すか。プログレッシブの映像は、FrameOutputFilm のほかは元のまま出す。
type FrameOutput int

const (
	// FrameOutputFrames は、インターレースをフレームごとに解除し、29.97 fps で出すこと。
	FrameOutputFrames FrameOutput = iota
	// FrameOutputFields は、インターレースをフィールドごとに 1 フレームにして、59.94 fps で出すこと (#499)。
	FrameOutputFields
	// FrameOutputFilm は、2:3 プルダウンの映像を 24p に組み直し、23.976 fps で出すこと (#3433)。録画の MP4 への変換だけが使う。
	FrameOutputFilm
)

// FilmFilter は、2:3 プルダウンの映像を 24p に組み直す FFmpeg のフィルター (#3433)。GPU で処理できるフィルターがないので、CPU で処理する。
//   - fps は、受信の途切れを同じフレームで埋める。decimate は、フレームの数から時刻を決めるので、埋めないと途切れた分だけ映像が短くなり、音声とずれる。
//   - fieldmatch は、フィールドを組み直して元のフレームに戻す。combmatch=full で、組み直しても縞の残るフレーム (60i のテロップなど) を見つける。
//   - bwdif は、その縞の残るフレームだけを解除する。
//   - decimate は、5 フレームに 1 つある、同じ絵のフレームを除く。
const FilmFilter = "fps=30000/1001,fieldmatch=combmatch=full,bwdif=0:-1:1,decimate"

// frameOutput は、ライブ視聴と録画の再生で、この画質のフレームの作り方を返す。
func (p *Preset) frameOutput() FrameOutput {
	if p.Fields {
		return FrameOutputFields
	}

	return FrameOutputFrames
}
