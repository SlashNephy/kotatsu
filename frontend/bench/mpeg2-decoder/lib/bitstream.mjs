// MPEG-2 の映像のストリームのヘッダーだけを読み、デコーダが出すはずのフレームの並びと属性を求める。
// 検査するデコーダとは別に書いたもので、期待値に使う (ITU-T H.262 6.2、6.3)。
const pictureStart = 0x00;
const sequenceHeader = 0xb3;
const extensionStart = 0xb5;
const sequenceEnd = 0xb7;
const groupStart = 0xb8;

const frameStructure = 3;
const topField = 1;

export const pictureTypes = ['?', 'I', 'P', 'B', 'D'];

// startCodes は、スタートコードの位置と値を順に返す。
function* startCodes(data) {
  for (let at = 0; ; at += 3) {
    at = data.indexOf(1, at + 2) - 2;
    if (at < 0) {
      return;
    }
    if (data[at] === 0 && data[at + 1] === 0) {
      yield { at, code: data[at + 3] };
    } else {
      at -= 2;
    }
  }
}

// splitPictures は、ストリームを、前に付くヘッダーを含めたピクチャごとに分ける。放送の PES と同じ単位になる。
// info は、そのピクチャのヘッダーから読んだもの。
export function splitPictures(data) {
  const pictures = [];
  let start = 0;
  let current = null;
  let sequence = null;
  const close = (end) => {
    pictures.push({ data: data.subarray(start, end), info: current });
    start = end;
    current = null;
  };
  for (const { at, code } of startCodes(data)) {
    if (current !== null && [pictureStart, sequenceHeader, groupStart].includes(code)) {
      close(at);
    }
    const body = data.subarray(at + 4, at + 24);
    if (code === sequenceHeader) {
      sequence = {
        width: (body[0] << 4) | (body[1] >> 4),
        height: ((body[1] & 0x0f) << 8) | body[2],
        matrixCoefficients: 2,
        mpeg2: false,
      };
    } else if (code === pictureStart) {
      current = {
        sequence,
        type: pictureTypes[(body[1] >> 3) & 7] ?? '?',
        structure: frameStructure,
        topFieldFirst: false,
        progressive: true,
      };
    } else if (code === sequenceEnd && current !== null) {
      current.endsSequence = true;
    } else if (code === extensionStart) {
      const id = body[0] >> 4;
      if (id === 1 && sequence !== null) {
        // sequence_extension。大きさの上位の 2 ビットずつが入る。
        sequence.mpeg2 = true;
        sequence.width |= (((body[1] & 1) << 1) | (body[2] >> 7)) << 12;
        sequence.height |= ((body[2] >> 5) & 3) << 12;
      } else if (id === 2 && sequence !== null && (body[0] & 1) !== 0) {
        // sequence_display_extension の colour_description。
        sequence.matrixCoefficients = body[3];
      } else if (id === 8 && current !== null) {
        // picture_coding_extension。
        current.structure = body[2] & 3;
        current.topFieldFirst = (body[3] & 0x80) !== 0;
        current.progressive = (body[4] & 0x80) !== 0;
      }
    }
  }
  if (current !== null) {
    close(data.length);
  }
  return pictures;
}

// expectedFrames は、ピクチャの並びから、映す順に並べたフレームの属性を求める。pts は、フレームの最初のピクチャの番号。
export function expectedFrames(pictures) {
  const coded = [];
  let open = null;
  for (const [index, { info }] of pictures.entries()) {
    if (open !== null && info.structure !== frameStructure && info.structure !== open.structure) {
      open.endsSequence ||= info.endsSequence;
      open = null;
      continue;
    }
    const frame = {
      width: info.sequence.width,
      height: info.sequence.height,
      matrixCoefficients: info.sequence.matrixCoefficients,
      interlaced: !info.progressive,
      topFieldFirst:
        info.structure === frameStructure ? info.topFieldFirst : info.structure === topField,
      pts: index,
      type: info.type,
      structure: info.structure,
      endsSequence: info.endsSequence,
    };
    coded.push(frame);
    open = info.structure === frameStructure ? null : frame;
  }

  // I と P は、次の I か P が来るまで待ってから映す。B はすぐに映す (6.1.1.11)。
  const shown = [];
  let held = null;
  for (const frame of coded) {
    if (frame.type === 'B') {
      shown.push(frame);
    } else {
      if (held !== null) {
        shown.push(held);
      }
      held = frame;
    }
    if (frame.endsSequence && held !== null) {
      shown.push(held);
      held = null;
    }
  }
  if (held !== null) {
    shown.push(held);
  }
  return shown.map(({ structure: _structure, endsSequence: _endsSequence, ...frame }) => frame);
}
