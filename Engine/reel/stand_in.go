//go:build reel && reeltest

package reel

// A stand-in for the iPhone's video chip, so that the tests run on any computer. It packs MPEG-4.

/*
#include "reel.h"
#include <stdlib.h>
#include <libavcodec/avcodec.h>
typedef struct { AVCodecContext *c; AVFrame *f; void *lane; } Stand;
static void sClose(void *v) { Stand *s = v; avcodec_free_context(&s->c); av_frame_free(&s->f); free(s); }
static void *sOpen(const SanctuaryFormat *m, void *lane) {
	Stand *s = calloc(1, sizeof *s);
	s->lane = lane;
	s->c = avcodec_alloc_context3(avcodec_find_encoder(AV_CODEC_ID_MPEG4));
	s->c->width = m->width; s->c->height = m->height; s->c->pix_fmt = AV_PIX_FMT_YUV420P; s->c->time_base = (AVRational){1, 30000};
	s->c->bit_rate = 4000000; s->c->gop_size = 600; s->c->flags |= AV_CODEC_FLAG_GLOBAL_HEADER;
	if (avcodec_open2(s->c, NULL, NULL) < 0) { sClose(s); return NULL; }
	s->f = av_frame_alloc();
	s->f->width = m->width; s->f->height = m->height; s->f->format = AV_PIX_FMT_YUV420P;
	av_frame_get_buffer(s->f, 0);
	return s;
}
static int32_t sFrame(void *v, const uint8_t *y, int32_t yr, const uint8_t *uv, int32_t uvr, int64_t time, int32_t fresh) {
	Stand *s = v;
	av_frame_make_writable(s->f);
	for (int r = 0; r < s->c->height; r++) memcpy(s->f->data[0] + r * s->f->linesize[0], y + r * yr, s->c->width);
	for (int r = 0; r < s->c->height / 2; r++) for (int x = 0; x < s->c->width / 2; x++) {
		s->f->data[1][r * s->f->linesize[1] + x] = uv[r * uvr + 2 * x];
		s->f->data[2][r * s->f->linesize[2] + x] = uv[r * uvr + 2 * x + 1];
	}
	s->f->pts = time / 3;
	s->f->pict_type = fresh ? AV_PICTURE_TYPE_I : AV_PICTURE_TYPE_NONE;
	if (avcodec_send_frame(s->c, s->f) < 0) return 0;
	AVPacket *p = av_packet_alloc();
	while (avcodec_receive_packet(s->c, p) >= 0) lanePressed(s->lane, p->data, p->size, time, p->flags & AV_PKT_FLAG_KEY, s->c->extradata, s->c->extradata_size);
	av_packet_free(&p);
	return 1;
}
static int32_t sFinish(void *v) { return 1; }
static SanctuaryPress stand(void) { return (SanctuaryPress){sOpen, sFrame, sFinish, sClose, AV_CODEC_ID_MPEG4}; }
*/
import "C"

func init() { press = C.stand() }
