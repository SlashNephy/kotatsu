import type NiconiComments from '@xpadev-net/niconicomments';
import {
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  type Ref,
  useInsertionEffect,
} from 'react';

import classes from './CommentCanvas.module.css';
import {
  compileMute,
  defaultCommentSettings,
  limitedComments,
  shouldDraw,
  toFormatted,
  type CommentSettings,
  type JikkyoComment,
} from './comments';
import { startFrameLoop } from '../yunomi/frameLoop';
import { useWatchMini } from '../yunomi/WatchHost';

// baseCommentScale は、niconicomments の既定の commentScale (1920 / 683)。文字の大きさの倍率は、これに掛ける。
const baseCommentScale = 1920 / 683;

export type CommentCanvasHandle = {
  // add は、コメントを足す。コメントの time は、clock と同じ時計の秒。
  add: (comments: JikkyoComment[]) => void;
};

type Props = {
  // clock は、今の時刻 (秒) を返す。ライブ視聴では経過時間、録画の再生では録画の始まりからの再生位置。
  clock: () => number;
  // drawing は、コメントを描くかどうか。隠れている間や、実況を切っている間は描かない。
  drawing: boolean;
  // settings は、コメントの表示とミュートの設定 (#488)。省けば既定値。
  settings?: CommentSettings;
  // retainSeconds を渡すと、今より retainSeconds 秒より前のコメントは、設定を変えて描き直すときに足し直さない。
  // ライブ視聴では、流れ終わったコメントを、見ている間ずっと持ち続けないようにする。録画では、戻って見るので省く。
  retainSeconds?: number;
  ref?: Ref<CommentCanvasHandle>;
};

// CommentCanvas は、実況のコメントを niconicomments で映像の上に流す (設計書 7.4)。
export function CommentCanvas({
  clock,
  drawing: drawingProp,
  settings = defaultCommentSettings,
  retainSeconds,
  ref,
}: Props) {
  // 小さなプレイヤー (#1602) では、コメントを流さない。受け取ったコメントは破棄せず、大きく戻したら流し直す。
  const mini = useWatchMini();
  const drawing = drawingProp && !mini;
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const rendererRef = useRef<NiconiComments | null>(null);
  // received は、受け取ったコメントと、niconicomments に渡す ID。設定を変えたときに、作り直した描画に足し直す。
  const received = useRef<{ comment: JikkyoComment; id: number }[]>([]);
  const nextID = useRef(0);
  const retainRef = useRef(retainSeconds);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    retainRef.current = retainSeconds;
  });
  const clockRef = useRef(clock);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    clockRef.current = clock;
  });
  // 描画を作り直すのは、描き方とミュートが変わったときだけにする。不透明度は canvas の style で変える。
  // ミュートの一覧は、ほかの設定を変えただけでも新しい配列で届くので、内容で比較する。
  const { speed, scale, showAll, mutedKeywords, mutedUsers, mutedCommands } = settings;
  const muteKey = JSON.stringify([mutedKeywords, mutedUsers, mutedCommands]);
  const view = useMemo(() => {
    const [keywords, users, commands] = JSON.parse(muteKey) as [
      CommentSettings['mutedKeywords'],
      string[],
      string[],
    ];

    return {
      speed,
      scale,
      showAll,
      muted: compileMute({
        ...defaultCommentSettings,
        mutedKeywords: keywords,
        mutedUsers: users,
        mutedCommands: commands,
      }),
    };
  }, [speed, scale, showAll, muteKey]);
  const viewRef = useRef(view);
  // 最新の値を、描いた後に ref へ入れる。ref のコールバックやほかの effect より先に入れるよう、useInsertionEffect を使う (#2626)。
  useInsertionEffect(() => {
    viewRef.current = view;
  });

  const draw = (
    renderer: NiconiComments,
    entries: readonly { comment: JikkyoComment; id: number }[],
  ) => {
    const { speed: currentSpeed, muted } = viewRef.current;
    const formatted = entries.flatMap(({ comment, id }) =>
      shouldDraw(comment) && !muted(comment) ? [toFormatted(comment, id, currentSpeed)] : [],
    );
    if (formatted.length > 0) {
      renderer.addComments(...formatted);
    }
  };
  const add = (comments: JikkyoComment[]) => {
    const entries = comments.map((comment) => ({ comment, id: nextID.current++ }));
    const retain = retainRef.current;
    if (retain !== undefined) {
      const since = clockRef.current() - retain;
      received.current = received.current.filter(({ comment }) => comment.time >= since);
    }
    received.current.push(...entries);
    const renderer = rendererRef.current;
    if (renderer !== null) {
      draw(renderer, entries);
    }
  };
  // ハンドルは作り直さない。作り直すと、受け取った側がコメントを足し直し、同じコメントが重なって流れる。
  // add は ref だけを使うので、最初のハンドルのままでよい。
  useImperativeHandle(ref, () => ({ add }), []);

  // niconicomments は大きいので、実況を出すときに読む。設定を変えたら作り直し、受け取ったコメントを足し直す。
  useEffect(() => {
    const canvas = canvasRef.current;
    if (canvas === null) {
      return;
    }
    let destroyed = false;
    void import('@xpadev-net/niconicomments').then(({ default: Renderer }) => {
      if (destroyed) {
        return;
      }
      // canvas をそのまま渡すと、niconicomments は instanceof HTMLCanvasElement で canvas かを見分ける。
      // 別のウィンドウ (Document Picture-in-Picture) の canvas は、そのウィンドウの HTMLCanvasElement なので見分けられず、
      // 描画を作れない。描画先は、こちらで作って渡す。
      rendererRef.current = new Renderer(Renderer.internal.renderer.createRenderer(canvas), [], {
        format: 'formatted',
        mode: 'default',
        keepCA: true,
        config: {
          commentScale: {
            html5: baseCommentScale * view.scale,
            flash: baseCommentScale * view.scale,
          },
          // すべては出さないなら、同時に出すコメントを減らし、古いものから隠す。
          ...(view.showAll ? {} : { commentLimit: limitedComments }),
        },
      });
      draw(rendererRef.current, received.current);
    });

    return () => {
      destroyed = true;
      rendererRef.current?.destroy();
      rendererRef.current = null;
    };
    // draw は viewRef を読むので、依存に入れない。
  }, [view]);

  // 画面の更新に合わせて描く。video の timeupdate は間隔が粗く、コメントがかくつく。
  // 別のウィンドウ (Document Picture-in-Picture) へ移したら、移った先のウィンドウの画面の更新に合わせる (#2334)。
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!drawing || canvas === null) {
      rendererRef.current?.clear();

      return;
    }

    return startFrameLoop(canvas, () => {
      rendererRef.current?.drawCanvas(Math.round(clockRef.current() * 100));
    });
  }, [drawing]);

  // data-overlay は、キャプチャに含める canvas のマーク。
  return (
    <canvas
      ref={canvasRef}
      className={classes.canvas}
      style={{ opacity: settings.opacity }}
      width={1920}
      height={1080}
      data-overlay="comments"
    />
  );
}
