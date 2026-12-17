// ブラウザ内でデコードする経路 (#1516、設計書 7.2) で、FFmpeg の AAC のデコーダを JS から呼ぶための薄い口。
// ADTS のフレームを 1 つずつ受け取り、デコードする。映像は vendor/mpeg2-decoder でデコードする。
// デコードしたサンプルは、WASM のメモリを指すまま JS に見せる。指したメモリは、次に dec_receive を呼ぶまで使える。
//
// 時刻は、JS が伸ばした PTS (90kHz) を double で受け渡す。PTS のないフレームは、frame_has_pts が 0 を返す。
#include <emscripten/emscripten.h>
#include <libavcodec/avcodec.h>
#include <libavutil/frame.h>
#include <libavutil/mem.h>
#include <string.h>

typedef struct Dec {
  AVCodecContext *c;
  AVPacket *pkt;
  AVFrame *f;
} Dec;

static int64_t to_ts(double pts) { return pts != pts ? AV_NOPTS_VALUE : (int64_t)pts; }

EMSCRIPTEN_KEEPALIVE void dec_close(Dec *d) {
  if (!d) return;
  av_packet_free(&d->pkt);
  av_frame_free(&d->f);
  avcodec_free_context(&d->c);
  av_free(d);
}

// dec_open は、デコーダを開く。開けなければ NULL を返す。
EMSCRIPTEN_KEEPALIVE Dec *dec_open(void) {
  const AVCodec *codec = avcodec_find_decoder(AV_CODEC_ID_AAC);
  if (!codec) return NULL;
  Dec *d = av_mallocz(sizeof(Dec));
  if (!d) return NULL;
  d->c = avcodec_alloc_context3(codec);
  d->pkt = av_packet_alloc();
  d->f = av_frame_alloc();
  if (!d->c || !d->pkt || !d->f) {
    dec_close(d);
    return NULL;
  }
  // スレッドは使わない (crossOriginIsolated が要らないようにする)。
  d->c->thread_count = 1;
  if (avcodec_open2(d->c, codec, NULL) < 0) {
    dec_close(d);
    return NULL;
  }
  return d;
}

// dec_send は、ADTS のフレームをデコーダへ送る。buf が NULL なら、残りを出させる (drain)。
EMSCRIPTEN_KEEPALIVE int dec_send(Dec *d, const uint8_t *buf, int size, double pts) {
  av_packet_unref(d->pkt);
  if (!buf) return avcodec_send_packet(d->c, NULL);
  if (av_new_packet(d->pkt, size) < 0) return -1;
  memcpy(d->pkt->data, buf, size);
  d->pkt->pts = to_ts(pts);
  return avcodec_send_packet(d->c, d->pkt);
}

// dec_receive は、デコードしたフレームを 1 つ受け取る。受け取れたら 0、まだなければ負の値 (AVERROR(EAGAIN) など)。
EMSCRIPTEN_KEEPALIVE int dec_receive(Dec *d) { return avcodec_receive_frame(d->c, d->f); }

// dec_flush は、デコーダの中に残っているデータを破棄する。選局したときと、飛んだときに呼ぶ。
EMSCRIPTEN_KEEPALIVE void dec_flush(Dec *d) { avcodec_flush_buffers(d->c); }

EMSCRIPTEN_KEEPALIVE uint8_t *frame_data(Dec *d, int i) { return d->f->data[i]; }
EMSCRIPTEN_KEEPALIVE int frame_format(Dec *d) { return d->f->format; }
EMSCRIPTEN_KEEPALIVE int frame_has_pts(Dec *d) { return d->f->pts != AV_NOPTS_VALUE; }
EMSCRIPTEN_KEEPALIVE double frame_pts(Dec *d) { return (double)d->f->pts; }
EMSCRIPTEN_KEEPALIVE int frame_nb_samples(Dec *d) { return d->f->nb_samples; }
EMSCRIPTEN_KEEPALIVE int frame_sample_rate(Dec *d) { return d->f->sample_rate; }
EMSCRIPTEN_KEEPALIVE int frame_channels(Dec *d) { return d->f->ch_layout.nb_channels; }

// buf_alloc と buf_free は、JS がデータを WASM へ渡すための領域を取る。
EMSCRIPTEN_KEEPALIVE uint8_t *buf_alloc(int n) { return av_malloc(n); }
EMSCRIPTEN_KEEPALIVE void buf_free(uint8_t *p) { av_free(p); }
