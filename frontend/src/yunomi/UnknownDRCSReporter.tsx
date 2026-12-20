import { useEffect } from 'react';
import { graphql, useMutation } from 'react-relay';

import type { UnknownDRCSReporterMutation } from './__generated__/UnknownDRCSReporterMutation.graphql';
import { returnReports, takeReports, type DRCSGlyph } from './drcs';

// reportInterval は、置き換えられなかった外字をサーバーに送る間隔 (ミリ秒)。
const reportInterval = 30_000;
// maxGlyphs は、1 回に送る外字の数の上限。サーバーが受け付ける数と同じにする。
const maxGlyphs = 20;

const mutation = graphql`
  mutation UnknownDRCSReporterMutation($glyphs: [DrcsGlyphInput!]!) {
    reportUnknownDrcs(glyphs: $glyphs)
  }
`;

// base64 は、外字の画像を Base64 にする。
function base64(binary: ArrayBuffer): string {
  return btoa(String.fromCharCode(...new Uint8Array(binary)));
}

// UnknownDRCSReporter は、視聴の画面に出た、置き換えられなかった字幕と文字スーパーの外字を、しばらくごとにサーバーへ送る (#2926)。
// 管理者が /admin/captions でまとめて登録できるよう、サーバーが集める。何も描かない。
export function UnknownDRCSReporter() {
  const [commit] = useMutation<UnknownDRCSReporterMutation>(mutation);

  useEffect(() => {
    let sending = false;
    const report = () => {
      if (sending) {
        return;
      }
      const glyphs: DRCSGlyph[] = takeReports(maxGlyphs);
      if (glyphs.length === 0) {
        return;
      }
      sending = true;
      commit({
        variables: {
          glyphs: glyphs.map((glyph) => ({
            width: glyph.width,
            height: glyph.height,
            // aribb24.js の depth は 1 画素のビット数で、サーバーの depth は階調の数なので、変える。
            depth: 2 ** glyph.depth,
            pattern: base64(glyph.binary),
          })),
        },
        onCompleted: () => {
          sending = false;
        },
        // 送れなければ、次に送る。
        onError: () => {
          sending = false;
          returnReports(glyphs);
        },
      });
    };
    const timer = setInterval(report, reportInterval);

    return () => clearInterval(timer);
  }, [commit]);

  return null;
}
