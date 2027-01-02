//go:build reel

#include "reel.h"
#include <math.h>
#include <stdlib.h>
#include <string.h>
#include <libavcodec/avcodec.h>
#include <libavfilter/avfilter.h>
#include <libavfilter/buffersink.h>
#include <libavfilter/buffersrc.h>
#include <libavformat/avformat.h>
#include <libavutil/channel_layout.h>
#include <libavutil/avstring.h>
#include <libavutil/dovi_meta.h>
#include <libavutil/intreadwrite.h>
#include <libavutil/opt.h>
#include <libavutil/pixdesc.h>
#include <libswresample/swresample.h>

#define SHIFT 10.0 // every time is moved up by this, so that none is below zero
#define BLOCK 4096 // samples in a FLAC frame. Pieces of decoded sound are cut at multiples of it.
static const AVRational CLOCK = {1, 90000};

void reelExplain(int error, char *text, int size) { av_strerror(error, text, size); }

static int stopped(void *flag) { return flag && *(volatile int *)flag; }

static int openFile(const char *path, AVFormatContext **file, volatile int *stop) {
	av_log_set_level(AV_LOG_FATAL);
	AVFormatContext *f = avformat_alloc_context();
	if (!f) return AVERROR(ENOMEM);
	f->interrupt_callback = (AVIOInterruptCB){stopped, (void *)stop};
	f->flags |= AVFMT_FLAG_GENPTS;
	AVDictionary *options = NULL;
	av_dict_set(&options, "protocol_whitelist", "file", 0); // a file can't make it fetch anything else
	int e = avformat_open_input(&f, path, NULL, &options);
	av_dict_free(&options);
	if (e < 0) return e;
	if ((e = avformat_find_stream_info(f, NULL)) < 0) { avformat_close_input(&f); return e; }
	*file = f;
	return 0;
}

static int is(const AVFormatContext *f, const char *name) { return strstr(f->iformat->name, name) != NULL; }

static double origin(const AVFormatContext *f) { return f->start_time == AV_NOPTS_VALUE ? 0 : f->start_time / (double)AV_TIME_BASE; }

// Can Apple's player take the picture as it is?
static int fitsPicture(const AVFormatContext *f, const AVStream *s, int av1) {
	const AVCodecParameters *p = s->codecpar;
	if (!is(f, "matroska") && !is(f, "mov") && !is(f, "mpegts")) return 0; // others have unreliable times
	if (p->field_order != AV_FIELD_UNKNOWN && p->field_order != AV_FIELD_PROGRESSIVE) return 0;
	if (p->extradata_size < 7) return 0;
	switch (p->codec_id) {
	case AV_CODEC_ID_H264: return (p->format == AV_PIX_FMT_YUV420P || p->format == AV_PIX_FMT_YUVJ420P) && p->level <= 62;
	case AV_CODEC_ID_HEVC: return p->format == AV_PIX_FMT_YUV420P || p->format == AV_PIX_FMT_YUVJ420P || p->format == AV_PIX_FMT_YUV420P10;
	case AV_CODEC_ID_AV1: return av1;
	default: return 0;
	}
}

static int fitsSound(const AVFormatContext *f, const AVStream *s) {
	const AVCodecParameters *p = s->codecpar;
	if (!is(f, "matroska") && !is(f, "mov")) return 0;
	switch (p->codec_id) {
	case AV_CODEC_ID_AAC: return p->extradata_size >= 2 && p->ch_layout.nb_channels <= 6;
	case AV_CODEC_ID_AC3: case AV_CODEC_ID_EAC3: return 1;
	default: return 0;
	}
}

static int onlyDolby(const AVCodecParameters *p) {
	const AVPacketSideData *d = av_packet_side_data_get(p->coded_side_data, p->nb_coded_side_data, AV_PKT_DATA_DOVI_CONF);
	return p->codec_id == AV_CODEC_ID_HEVC && d && ((const AVDOVIDecoderConfigurationRecord *)d->data)->dv_profile == 5;
}

static int canDecode(const AVStream *s) { return avcodec_find_decoder(s->codecpar->codec_id) != NULL; }

static int addMark(ReelInfo *info, int *room, double at) {
	if (info->marks && at <= info->mark[info->marks - 1] + 0.001) return 0;
	if (info->marks == *room) {
		*room = *room ? *room * 2 : 1024;
		double *more = realloc(info->mark, *room * sizeof(double));
		if (!more) return AVERROR(ENOMEM);
		info->mark = more;
	}
	info->mark[info->marks++] = at;
	return 0;
}

int reelLook(const char *path, int av1, ReelInfo *info, volatile int *stop) {
	memset(info, 0, sizeof *info);
	AVFormatContext *f = NULL;
	AVPacket *packet = NULL;
	int e = openFile(path, &f, stop);
	if (e < 0) return e;
	info->length = f->duration == AV_NOPTS_VALUE ? 0 : f->duration / (double)AV_TIME_BASE;
	info->video = -1;
	int best = av_find_best_stream(f, AVMEDIA_TYPE_AUDIO, -1, -1, NULL, 0);
	for (unsigned i = 0; i < f->nb_streams; i++) {
		AVStream *s = f->streams[i];
		AVCodecParameters *p = s->codecpar;
		s->discard = AVDISCARD_ALL;
		if (p->codec_type == AVMEDIA_TYPE_VIDEO && info->video < 0 && !(s->disposition & (AV_DISPOSITION_ATTACHED_PIC | AV_DISPOSITION_TIMED_THUMBNAILS)) && p->width > 0) {
			info->copied = fitsPicture(f, s, av1);
			if (!info->copied && (!canDecode(s) || p->codec_id == AV_CODEC_ID_AV1)) { e = AVERROR_DECODER_NOT_FOUND; goto out; }
			info->video = i;
			info->width = p->width;
			info->height = p->height;
			info->transfer = p->color_trc;
			info->profile = p->profile;
			info->level = p->level;
			info->dolby = onlyDolby(p);
			info->fps = av_q2d(av_guess_frame_rate(f, s, NULL));
			av_strlcpy(info->codec, avcodec_get_name(p->codec_id), sizeof info->codec);
		} else if (p->codec_type == AVMEDIA_TYPE_AUDIO && info->sounds < 32 && p->ch_layout.nb_channels > 0 && p->sample_rate > 0) {
			int copied = fitsSound(f, s);
			if (!copied && !canDecode(s)) continue;
			ReelSound *a = &info->sound[info->sounds++];
			a->index = i;
			a->copied = copied;
			a->channels = p->ch_layout.nb_channels;
			a->chosen = (int)i == best;
			av_strlcpy(a->codec, avcodec_get_name(p->codec_id), sizeof a->codec);
			AVDictionaryEntry *t = av_dict_get(s->metadata, "language", NULL, 0);
			if (t) av_strlcpy(a->language, t->value, sizeof a->language);
			t = av_dict_get(s->metadata, "title", NULL, 0);
			if (t) av_strlcpy(a->title, t->value, sizeof a->title);
		}
	}
	if (info->video < 0 && !info->sounds) { e = AVERROR_STREAM_NOT_FOUND; goto out; }
	if (!(info->fps >= 1 && info->fps <= 240)) info->fps = 25;
	if (!info->copied && info->length > 0) goto out;

	// Where can a piece start? The file's own index says so. Without one, walk through the file.
	double zero = origin(f);
	int room = 0, lead = info->video >= 0 ? info->video : info->sound[0].index;
	AVStream *s = f->streams[lead];
	s->discard = AVDISCARD_DEFAULT;
	if (info->copied && is(f, "mov")) { // these always have an index, with the times of decoding
		int n = avformat_index_get_entries_count(s);
		for (int i = 0; i < n; i++) {
			const AVIndexEntry *x = avformat_index_get_entry(s, i);
			if (x->flags & AVINDEX_KEYFRAME && !(x->flags & AVINDEX_DISCARD_FRAME)) if ((e = addMark(info, &room, x->timestamp * av_q2d(s->time_base) - zero)) < 0) goto out;
		}
		if (info->marks && info->length > 0) goto out;
		info->marks = 0;
	}
	if (info->copied && is(f, "matroska")) {
		av_seek_frame(f, lead, s->start_time == AV_NOPTS_VALUE ? 0 : s->start_time, AVSEEK_FLAG_BACKWARD); // reads the index
		int n = avformat_index_get_entries_count(s);
		for (int i = 0; i < n; i++) {
			const AVIndexEntry *x = avformat_index_get_entry(s, i);
			if (x->flags & AVINDEX_KEYFRAME) if ((e = addMark(info, &room, x->timestamp * av_q2d(s->time_base) - zero)) < 0) goto out;
		}
		if (info->length > 300 && info->marks > 1 && info->mark[info->marks - 1] > info->length - 60 && info->mark[0] < 1) goto out; // short ones are quickly walked through
		info->marks = 0;
	}
	if (!(packet = av_packet_alloc())) { e = AVERROR(ENOMEM); goto out; }
	if ((e = avformat_seek_file(f, -1, INT64_MIN, 0, INT64_MAX, AVSEEK_FLAG_BYTE)) < 0) avformat_seek_file(f, lead, INT64_MIN, s->start_time == AV_NOPTS_VALUE ? 0 : s->start_time, INT64_MAX, 0);
	double end = 0;
	while ((e = av_read_frame(f, packet)) >= 0) {
		if (packet->stream_index == lead) {
			int64_t t = packet->pts != AV_NOPTS_VALUE ? packet->pts : packet->dts;
			if (t != AV_NOPTS_VALUE) {
				double at = t * av_q2d(s->time_base) - zero;
				end = fmax(end, at + packet->duration * av_q2d(s->time_base));
				if (info->copied && packet->pts != AV_NOPTS_VALUE && (packet->flags & AV_PKT_FLAG_KEY)) if (addMark(info, &room, at) < 0) { e = AVERROR(ENOMEM); break; }
			}
		}
		av_packet_unref(packet);
		if (stopped((void *)stop)) { e = AVERROR_EXIT; break; }
	}
	if (e == AVERROR_EXIT || e == AVERROR(ENOMEM)) goto out;
	e = 0; // a file that breaks off plays until there
	if (end > 0) info->length = end;
	if (info->length <= 0) e = AVERROR_INVALIDDATA;
out:
	av_packet_free(&packet);
	avformat_close_input(&f);
	if (e < 0) { free(info->mark); info->mark = NULL; info->marks = 0; }
	return e < 0 ? e : 0;
}

// MARK: A lane

struct Lane {
	AVFormatContext *in;
	AVStream *stream;
	int seekBy, sound, copied;
	double zero, fps;
	volatile int *stop;
	AVPacket *packet;
	int held, over; // the packet belongs to the next piece; the file has ended
	double next; // where the last piece ended, or -1

	AVPacket **queue; // the piece being made
	int queued, room;
	AVCodecParameters *out; // what goes into the MP4
	AVRational outBase;
	uint8_t *made;
	int headSize, madeSize;

	// Copied sound: times that don't wobble.
	int64_t due;
	AVPacket *lastSound;

	// Decoding
	AVCodecContext *decoder;
	AVFrame *frame, *filtered;
	int decoded; // a picture waits in filtered, or sound in waiting
	AVFilterGraph *graph;
	AVFilterContext *graphIn, *graphOut;
	int graphWidth, graphHeight, graphFormat;
	SanctuaryPress press;
	void *machine;
	SanctuaryFormat format;
	int pressError;
	int64_t lastTime;

	SwrContext *swr;
	int swrRate, swrFormat;
	AVChannelLayout swrLayout;
	AVCodecContext *flac;
	uint8_t *waiting; // decoded samples, interleaved
	int waitingCount, waitingRoom, used;
	int64_t waitingAt; // number of their first sample
	AVFrame *block;
	int filled;
	int64_t at; // number of the next sample to put in a block
};

static int keep(Lane *l, AVPacket *p) {
	if (l->queued == l->room) {
		int room = l->room ? l->room * 2 : 256;
		AVPacket **more = av_realloc_array(l->queue, room, sizeof *more);
		if (!more) return AVERROR(ENOMEM);
		l->queue = more;
		l->room = room;
	}
	AVPacket *copy = av_packet_alloc();
	if (!copy) return AVERROR(ENOMEM);
	av_packet_move_ref(copy, p);
	l->queue[l->queued++] = copy;
	return 0;
}

static void empty(Lane *l) {
	for (int i = 0; i < l->queued; i++) av_packet_free(&l->queue[i]);
	l->queued = 0;
}

void laneClose(Lane *l) {
	if (!l) return;
	if (l->machine) l->press.close(l->machine);
	empty(l);
	av_free(l->queue);
	av_free(l->made);
	av_free(l->waiting);
	av_packet_free(&l->packet);
	av_packet_free(&l->lastSound);
	av_frame_free(&l->frame);
	av_frame_free(&l->filtered);
	av_frame_free(&l->block);
	avfilter_graph_free(&l->graph);
	avcodec_free_context(&l->decoder);
	avcodec_free_context(&l->flac);
	swr_free(&l->swr);
	av_channel_layout_uninit(&l->swrLayout);
	avcodec_parameters_free(&l->out);
	avformat_close_input(&l->in);
	free(l);
}

static int openFlac(Lane *l) {
	const AVCodecParameters *p = l->stream->codecpar;
	AVCodecContext *c = l->flac = avcodec_alloc_context3(avcodec_find_encoder(AV_CODEC_ID_FLAC));
	if (!c) return AVERROR(ENOMEM);
	int n = p->ch_layout.nb_channels, deep = l->decoder->bits_per_raw_sample > 16 || p->codec_id == AV_CODEC_ID_DTS || p->codec_id == AV_CODEC_ID_TRUEHD;
	c->sample_rate = p->sample_rate > 48000 ? (p->sample_rate % 44100 ? 48000 : 44100) : p->sample_rate < 16000 ? 16000 : p->sample_rate;
	if (n > 6) n = 6;
	av_channel_layout_default(&c->ch_layout, n);
	c->sample_fmt = deep ? AV_SAMPLE_FMT_S32 : AV_SAMPLE_FMT_S16;
	if (deep) c->bits_per_raw_sample = 24;
	c->time_base = (AVRational){1, c->sample_rate};
	c->compression_level = 2;
	c->frame_size = BLOCK;
	c->flags |= AV_CODEC_FLAG_GLOBAL_HEADER;
	int e = avcodec_open2(c, c->codec, NULL);
	if (e < 0) return e;
	l->outBase = c->time_base;
	if (!(l->block = av_frame_alloc())) return AVERROR(ENOMEM);
	return avcodec_parameters_from_context(l->out, c);
}

Lane *laneOpen(const char *path, const ReelInfo *info, int stream, int copied, const SanctuaryPress *press, int *error) {
	Lane *l = calloc(1, sizeof *l);
	int e = AVERROR(ENOMEM);
	if (!l) goto bad;
	if ((e = openFile(path, &l->in, NULL)) < 0) goto bad;
	e = AVERROR(ENOMEM);
	if (!(l->packet = av_packet_alloc()) || !(l->lastSound = av_packet_alloc()) || !(l->frame = av_frame_alloc()) || !(l->filtered = av_frame_alloc()) || !(l->out = avcodec_parameters_alloc())) goto bad;
	if (stream < 0 || stream >= (int)l->in->nb_streams) { e = AVERROR_STREAM_NOT_FOUND; goto bad; }
	l->stream = l->in->streams[stream];
	l->seekBy = info->video >= 0 && info->video < (int)l->in->nb_streams ? info->video : stream;
	l->sound = l->stream->codecpar->codec_type == AVMEDIA_TYPE_AUDIO;
	l->copied = copied;
	l->zero = origin(l->in);
	l->fps = info->fps;
	l->next = -1;
	for (unsigned i = 0; i < l->in->nb_streams; i++) l->in->streams[i]->discard = (int)i == stream ? AVDISCARD_DEFAULT : AVDISCARD_ALL;
	AVCodecParameters *p = l->stream->codecpar;
	if (copied) {
		if ((e = avcodec_parameters_copy(l->out, p)) < 0) goto bad;
		l->out->codec_tag = p->codec_id == AV_CODEC_ID_HEVC ? MKTAG('h', 'v', 'c', '1') : p->codec_id == AV_CODEC_ID_H264 ? MKTAG('a', 'v', 'c', '1') : 0;
		if (onlyDolby(p)) l->out->codec_tag = MKTAG('d', 'v', 'h', '1');
		l->outBase = l->sound ? (AVRational){1, p->sample_rate} : CLOCK;
	} else {
		const AVCodec *codec = avcodec_find_decoder(p->codec_id);
		if (!codec) { e = AVERROR_DECODER_NOT_FOUND; goto bad; }
		if (!(l->decoder = avcodec_alloc_context3(codec))) goto bad;
		if ((e = avcodec_parameters_to_context(l->decoder, p)) < 0) goto bad;
		l->decoder->pkt_timebase = l->stream->time_base;
		l->decoder->thread_count = l->sound ? 1 : 0;
		if ((e = avcodec_open2(l->decoder, codec, NULL)) < 0) goto bad;
		if (l->sound) { if ((e = openFlac(l)) < 0) goto bad; }
		else {
			if (!press || !press->open) { e = AVERROR_ENCODER_NOT_FOUND; goto bad; }
			l->press = *press;
			l->outBase = CLOCK;
			const AVPixFmtDescriptor *d = av_pix_fmt_desc_get(p->format);
			l->format = (SanctuaryFormat){
				.width = FFMAX(p->width & ~1, 64), .height = FFMAX(p->height & ~1, 64), .deep = d && d->comp[0].depth > 8,
				.full = p->color_range == AVCOL_RANGE_JPEG, .primaries = p->color_primaries, .transfer = p->color_trc, .matrix = p->color_space, .fps = l->fps,
			};
			if (d && d->flags & AV_PIX_FMT_FLAG_RGB) { l->format.full = 0; l->format.matrix = AVCOL_SPC_BT709; }
			if (l->format.matrix == AVCOL_SPC_RGB) l->format.matrix = AVCOL_SPC_BT709;
			l->out->codec_type = AVMEDIA_TYPE_VIDEO;
			l->out->codec_id = press->codec ? press->codec : AV_CODEC_ID_HEVC;
			l->out->codec_tag = press->codec ? 0 : MKTAG('h', 'v', 'c', '1');
			l->out->width = l->format.width;
			l->out->height = l->format.height;
			l->out->sample_aspect_ratio = av_guess_sample_aspect_ratio(l->in, l->stream, NULL);
			l->out->color_primaries = p->color_primaries;
			l->out->color_trc = p->color_trc;
			l->out->color_space = l->format.matrix;
			l->out->color_range = p->color_range;
			const AVPacketSideData *turn = av_packet_side_data_get(p->coded_side_data, p->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX);
			if (turn) {
				AVPacketSideData *copy = av_packet_side_data_new(&l->out->coded_side_data, &l->out->nb_coded_side_data, AV_PKT_DATA_DISPLAYMATRIX, turn->size, 0);
				if (copy) memcpy(copy->data, turn->data, turn->size);
			}
		}
	}
	return l;
bad:
	laneClose(l);
	*error = e;
	return NULL;
}

// The next packet of this lane's track, in l->packet.
static int pull(Lane *l) {
	if (l->held) { l->held = 0; return 0; }
	if (l->over) return AVERROR_EOF;
	for (;;) {
		if (stopped((void *)l->stop)) return AVERROR_EXIT;
		av_packet_unref(l->packet);
		int e = av_read_frame(l->in, l->packet);
		if (e < 0) {
			if (stopped((void *)l->stop)) return AVERROR_EXIT;
			if (e == AVERROR(EAGAIN)) continue;
			l->over = 1; // a damaged end is an end too
			return AVERROR_EOF;
		}
		if (l->packet->stream_index == l->stream->index) return 0;
	}
}

static double seconds(Lane *l, int64_t t) { return t * av_q2d(l->stream->time_base) - l->zero; }

static int jump(Lane *l, double to) {
	AVStream *s = l->in->streams[l->seekBy];
	l->held = l->over = l->decoded = 0;
	av_packet_unref(l->packet);
	int64_t t = llrint((fmax(to, 0) + l->zero) / av_q2d(s->time_base));
	int e = -1;
	if (to > 0 || !is(l->in, "mpegts")) e = av_seek_frame(l->in, l->seekBy, t, AVSEEK_FLAG_BACKWARD); // broadcasts can miss the start
	if (e < 0 && to > 0) e = avformat_seek_file(l->in, l->seekBy, INT64_MIN, t, INT64_MAX, AVSEEK_FLAG_ANY);
	if (e < 0) e = avformat_seek_file(l->in, -1, INT64_MIN, 0, INT64_MAX, AVSEEK_FLAG_BYTE); // from the top, then
	if (l->decoder) avcodec_flush_buffers(l->decoder);
	av_frame_unref(l->filtered);
	avfilter_graph_free(&l->graph);
	l->waitingCount = l->used = l->filled = 0;
	swr_free(&l->swr);
	return e;
}

// MARK: Copied as it is

static int later(const void *a, const void *b) {
	int64_t x = *(const int64_t *)a, y = *(const int64_t *)b;
	return x < y ? -1 : x > y;
}

static int copyPicture(Lane *l, double start, double end, int last) {
	double half = 0.5 / l->fps;
	if (half > 0.004) half = 0.004; // marks come from the same clock, so they match almost exactly
	int fresh = l->next != start, byDecoding = is(l->in, "mov"), e;
	if (fresh && (e = jump(l, is(l->in, "mpegts") ? start - 3 : start + 0.0005)) < 0) return e;
	while (!(e = pull(l))) {
		AVPacket *p = l->packet;
		if (p->pts == AV_NOPTS_VALUE) p->pts = p->dts;
		if (p->pts == AV_NOPTS_VALUE) continue;
		double at = seconds(l, byDecoding && p->dts != AV_NOPTS_VALUE ? p->dts : p->pts);
		if (p->flags & AV_PKT_FLAG_KEY) {
			if (!last && at >= end - half) { l->held = 1; break; }
			if (!l->queued && at < start - half) continue;
		} else if (!l->queued) continue;
		if ((e = keep(l, p)) < 0) return e;
	}
	if (e < 0 && e != AVERROR_EOF) return e;
	// Files like MKV don't say when to decode a frame, only when to show it. In order of showing, minus a little.
	if (!l->queued) return 0;
	int64_t *times = av_malloc_array(l->queued, sizeof *times), ahead = llrint(6 * 90000 / l->fps), frame = llrint(90000 / l->fps);
	if (!times) return AVERROR(ENOMEM);
	for (int i = 0; i < l->queued; i++) times[i] = llrint((seconds(l, l->queue[i]->pts) + SHIFT) * 90000);
	for (int i = 0; i < l->queued; i++) l->queue[i]->pts = times[i];
	qsort(times, l->queued, sizeof *times, later);
	for (int i = 1; i < l->queued; i++) if (times[i] <= times[i - 1]) times[i] = times[i - 1] + 1;
	for (int i = 0; i < l->queued; i++) {
		AVPacket *p = l->queue[i];
		p->dts = times[i] - ahead;
		if (p->pts < p->dts) p->pts = p->dts;
		p->duration = i + 1 < l->queued ? times[i + 1] - times[i] : frame;
	}
	av_free(times);
	return 0;
}

// How many samples a packet holds. The times in files like MKV are too coarse to tell.
static int samples(Lane *l, const AVPacket *p) {
	const AVCodecParameters *c = l->stream->codecpar;
	if (c->codec_id == AV_CODEC_ID_AC3) return 1536;
	if (c->codec_id == AV_CODEC_ID_EAC3) {
		static const int blocks[] = {1, 2, 3, 6};
		return p->size > 4 && p->data[4] >> 6 != 3 ? 256 * blocks[p->data[4] >> 4 & 3] : 1536;
	}
	if (c->frame_size > 0) return c->frame_size;
	return p->duration > 0 && av_rescale_q(p->duration, l->stream->time_base, l->outBase) > 1536 ? 2048 : 1024;
}

static int copySound(Lane *l, double start, double end, int last) {
	int e, rate = l->outBase.den, fresh = l->next != start, size = 1024;
	if (fresh) {
		if ((e = jump(l, start - 0.5)) < 0) return e;
		l->due = AV_NOPTS_VALUE;
	}
	while (!(e = pull(l))) {
		AVPacket *p = l->packet;
		int64_t t = p->pts != AV_NOPTS_VALUE ? p->pts : p->dts;
		double at = t == AV_NOPTS_VALUE ? NAN : seconds(l, t);
		size = samples(l, p);
		if (l->due != AV_NOPTS_VALUE && (isnan(at) || fabs((at + SHIFT) * rate - l->due) < size * 0.75)) at = l->due / (double)rate - SHIFT;
		if (isnan(at)) continue;
		if (!last && at >= end - 0.0001) { l->held = 1; break; }
		if (at < start - 0.0001) { av_packet_unref(l->lastSound); av_packet_ref(l->lastSound, p); continue; }
		p->pts = p->dts = llrint((at + SHIFT) * rate);
		if (l->due != AV_NOPTS_VALUE && p->pts < l->due) p->pts = p->dts = l->due;
		p->duration = size;
		l->due = p->pts + size;
		av_packet_unref(l->lastSound);
		if ((e = av_packet_ref(l->lastSound, p)) < 0 || (e = keep(l, p)) < 0) return e;
	}
	if (e < 0 && e != AVERROR_EOF) return e;
	if (!l->queued && l->lastSound->data) { // the sound is over before the picture, but a piece can't be empty
		AVPacket *p = l->packet;
		if (l->held) return 0;
		if ((e = av_packet_ref(p, l->lastSound)) < 0) return e;
		p->pts = p->dts = llrint((start + SHIFT) * rate);
		p->duration = size;
		return keep(l, p);
	}
	return 0;
}

// MARK: Decoded picture

static int buildGraph(Lane *l) {
	avfilter_graph_free(&l->graph);
	AVFrame *f = l->frame;
	char in[256], chain[256];
	l->graph = avfilter_graph_alloc();
	if (!l->graph) return AVERROR(ENOMEM);
	snprintf(in, sizeof in, "video_size=%dx%d:pix_fmt=%d:time_base=%d/%d:pixel_aspect=1/1:colorspace=%d:range=%d", f->width, f->height, f->format, l->stream->time_base.num, l->stream->time_base.den, f->colorspace, f->color_range);
	// Old recordings show half the lines at a time, which looks like a comb on today's screens.
	snprintf(chain, sizeof chain, "yadif=deint=interlaced,scale=%d:%d:out_range=%s,format=%s", l->format.width, l->format.height, l->format.full ? "full" : "limited", l->format.deep ? "p010le" : "nv12");
	int e;
	if ((e = avfilter_graph_create_filter(&l->graphIn, avfilter_get_by_name("buffer"), "in", in, NULL, l->graph)) < 0) return e;
	if ((e = avfilter_graph_create_filter(&l->graphOut, avfilter_get_by_name("buffersink"), "out", NULL, NULL, l->graph)) < 0) return e;
	AVFilterInOut *from = avfilter_inout_alloc(), *to = avfilter_inout_alloc();
	if (!from || !to) { avfilter_inout_free(&from); avfilter_inout_free(&to); return AVERROR(ENOMEM); }
	*from = (AVFilterInOut){av_strdup("in"), l->graphIn, 0, NULL};
	*to = (AVFilterInOut){av_strdup("out"), l->graphOut, 0, NULL};
	e = avfilter_graph_parse_ptr(l->graph, chain, &to, &from, NULL);
	avfilter_inout_free(&from);
	avfilter_inout_free(&to);
	if (e >= 0) e = avfilter_graph_config(l->graph, NULL);
	l->graphWidth = f->width;
	l->graphHeight = f->height;
	l->graphFormat = f->format;
	return e;
}

// The next finished frame, in l->filtered.
static int nextPicture(Lane *l, double from) {
	int e;
	if (l->decoded) { l->decoded = 0; return 0; }
	for (;;) {
		if (l->graph) {
			av_frame_unref(l->filtered);
			e = av_buffersink_get_frame(l->graphOut, l->filtered);
			if (e != AVERROR(EAGAIN)) return e;
		}
		e = avcodec_receive_frame(l->decoder, l->frame);
		if (e == AVERROR(EAGAIN)) {
			e = pull(l);
			if (e == AVERROR_EOF) { avcodec_send_packet(l->decoder, NULL); continue; }
			if (e < 0) return e;
			avcodec_send_packet(l->decoder, l->packet); // a damaged packet only costs its own frames
			continue;
		}
		if (e == AVERROR_EOF) {
			if (!l->graph) return e;
			if ((e = av_buffersrc_add_frame(l->graphIn, NULL)) < 0) return e;
			continue;
		}
		if (e < 0) { if (e == AVERROR(ENOMEM)) return e; continue; }
		l->frame->pts = l->frame->best_effort_timestamp;
		if (l->frame->pts != AV_NOPTS_VALUE && seconds(l, l->frame->pts) < from - 0.5) { av_frame_unref(l->frame); continue; }
		l->frame->sample_aspect_ratio = (AVRational){1, 1};
		if (!l->graph || l->frame->width != l->graphWidth || l->frame->height != l->graphHeight || l->frame->format != l->graphFormat)
			if ((e = buildGraph(l)) < 0) return e;
		if ((e = av_buffersrc_add_frame(l->graphIn, l->frame)) < 0) return e;
	}
}

void lanePressed(void *lane, const uint8_t *data, int32_t size, int64_t time, int32_t fresh, const uint8_t *extra, int32_t extraSize) {
	Lane *l = lane;
	AVPacket *p = av_packet_alloc();
	if (!p || av_new_packet(p, size) < 0) { l->pressError = AVERROR(ENOMEM); av_packet_free(&p); return; }
	memcpy(p->data, data, size);
	p->pts = p->dts = time;
	if (fresh) p->flags |= AV_PKT_FLAG_KEY;
	if (keep(l, p) < 0) l->pressError = AVERROR(ENOMEM);
	av_packet_free(&p);
	if (extraSize > 0 && !l->out->extradata_size) {
		l->out->extradata = av_mallocz(extraSize + AV_INPUT_BUFFER_PADDING_SIZE);
		if (!l->out->extradata) { l->pressError = AVERROR(ENOMEM); return; }
		memcpy(l->out->extradata, extra, extraSize);
		l->out->extradata_size = extraSize;
	}
}

static int pressPicture(Lane *l, double start, double end, int last) {
	int e, fresh = l->next != start, count = 0;
	if (fresh || !l->machine) {
		if (fresh && (e = jump(l, start - 0.2)) < 0) return e; // a little early, since some frames need the ones before
		if (l->machine) l->press.close(l->machine);
		l->machine = l->press.open(&l->format, l);
		if (!l->machine) return AVERROR_ENCODER_NOT_FOUND;
		l->lastTime = 0;
	}
	l->pressError = 0;
	while (!(e = nextPicture(l, start))) {
		AVFrame *f = l->filtered;
		double at = f->pts == AV_NOPTS_VALUE ? (l->lastTime / 90000.0 - SHIFT + 1 / l->fps) : f->pts * av_q2d(av_buffersink_get_time_base(l->graphOut)) - l->zero;
		if (at < start - 0.001) continue;
		if (!last && at >= end - 0.001) { l->decoded = 1; break; }
		int64_t time = llrint((at + SHIFT) * 90000);
		if (time <= l->lastTime) continue;
		if (!l->press.frame(l->machine, f->data[0], f->linesize[0], f->data[1], f->linesize[1], time, !count)) { e = AVERROR_EXTERNAL; break; }
		l->lastTime = time;
		count++;
	}
	if (e == AVERROR_EOF || !e) {
		e = 0;
		if (!count && l->filtered->data[0]) // nothing new in this stretch, so the picture stands still
			e = l->press.frame(l->machine, l->filtered->data[0], l->filtered->linesize[0], l->filtered->data[1], l->filtered->linesize[1], llrint((start + SHIFT) * 90000), 1) ? 0 : AVERROR_EXTERNAL;
	}
	if (!l->press.finish(l->machine) && !e) e = AVERROR_EXTERNAL;
	if (e < 0) return e;
	if (l->pressError) return l->pressError;
	int64_t frame = llrint(90000 / l->fps), edge = llrint((end + SHIFT) * 90000);
	if (l->decoded && l->filtered->pts != AV_NOPTS_VALUE) // the last one stays until the next piece's first
		edge = llrint((l->filtered->pts * av_q2d(av_buffersink_get_time_base(l->graphOut)) - l->zero + SHIFT) * 90000);
	for (int i = 0; i < l->queued; i++) {
		AVPacket *p = l->queue[i];
		p->duration = i + 1 < l->queued ? l->queue[i + 1]->pts - p->pts : last ? frame : FFMAX(edge - p->pts, 1);
	}
	return 0;
}

// MARK: Decoded sound

// Puts the next decoded samples in l->waiting.
static int nextSound(Lane *l) {
	AVCodecContext *c = l->flac;
	int e, width = av_get_bytes_per_sample(c->sample_fmt) * c->ch_layout.nb_channels;
	for (;;) {
		e = avcodec_receive_frame(l->decoder, l->frame);
		if (e == AVERROR(EAGAIN)) {
			e = pull(l);
			if (e == AVERROR_EOF) { avcodec_send_packet(l->decoder, NULL); continue; }
			if (e < 0) return e;
			avcodec_send_packet(l->decoder, l->packet);
			continue;
		}
		if (e == AVERROR_EOF || e == AVERROR(ENOMEM)) return e;
		if (e < 0) continue;
		AVFrame *f = l->frame;
		if (f->sample_rate <= 0 || f->nb_samples <= 0) continue;
		if (f->ch_layout.order == AV_CHANNEL_ORDER_UNSPEC) {
			int n = f->ch_layout.nb_channels;
			av_channel_layout_uninit(&f->ch_layout);
			av_channel_layout_default(&f->ch_layout, n);
		}
		if (!l->swr || l->swrRate != f->sample_rate || l->swrFormat != f->format || av_channel_layout_compare(&l->swrLayout, &f->ch_layout)) {
			if ((e = swr_alloc_set_opts2(&l->swr, &c->ch_layout, c->sample_fmt, c->sample_rate, &f->ch_layout, f->format, f->sample_rate, 0, NULL)) < 0 || (e = swr_init(l->swr)) < 0) return e;
			l->swrRate = f->sample_rate;
			l->swrFormat = f->format;
			if ((e = av_channel_layout_copy(&l->swrLayout, &f->ch_layout)) < 0) return e;
		}
		int64_t delay = swr_get_delay(l->swr, c->sample_rate);
		int most = swr_get_out_samples(l->swr, f->nb_samples);
		if (most > l->waitingRoom) {
			av_free(l->waiting);
			l->waitingRoom = 0;
			if (!(l->waiting = av_malloc((size_t)most * width))) return AVERROR(ENOMEM);
			l->waitingRoom = most;
		}
		int n = swr_convert(l->swr, &l->waiting, most, (const uint8_t **)f->extended_data, f->nb_samples);
		if (n < 0) return n;
		int64_t follow = l->waitingAt + l->waitingCount, t = f->best_effort_timestamp;
		if (t != AV_NOPTS_VALUE) t = llrint(seconds(l, t) * c->sample_rate) - delay;
		// Written times are rounded, so sound that follows closely simply continues.
		l->waitingAt = l->waitingCount && (t == AV_NOPTS_VALUE || llabs(t - follow) < c->sample_rate / 20) ? follow : t == AV_NOPTS_VALUE ? 0 : t;
		if (n == 0) continue;
		l->waitingCount = n;
		l->used = 0;
		return 0;
	}
}

static int sendBlock(Lane *l, int64_t first) {
	AVCodecContext *c = l->flac;
	l->block->nb_samples = l->filled;
	l->block->pts = first;
	l->filled = 0;
	int e = avcodec_send_frame(c, l->block);
	while (e >= 0) {
		AVPacket *p = av_packet_alloc();
		if (!p) return AVERROR(ENOMEM);
		e = avcodec_receive_packet(c, p);
		if (e >= 0) {
			p->pts = p->dts = p->pts + llrint(SHIFT * c->sample_rate);
			if (!p->duration) p->duration = l->block->nb_samples;
			e = keep(l, p);
		}
		av_packet_free(&p);
	}
	return e == AVERROR(EAGAIN) ? 0 : e;
}

static int decodeSound(Lane *l, double start, double end, int last) {
	AVCodecContext *c = l->flac;
	int e, width = av_get_bytes_per_sample(c->sample_fmt) * c->ch_layout.nb_channels, ended = 0;
	int64_t first = (int64_t)floor(start * c->sample_rate / BLOCK) * BLOCK, edge = (int64_t)floor(end * c->sample_rate / BLOCK + last) * BLOCK;
	edge = FFMAX(edge, first + BLOCK);
	if (l->next != start) {
		if ((e = jump(l, start - 0.5)) < 0) return e;
		l->at = first;
	}
	if (!l->block->data[0]) {
		l->block->format = c->sample_fmt;
		l->block->sample_rate = c->sample_rate;
		l->block->nb_samples = BLOCK;
		if ((e = av_channel_layout_copy(&l->block->ch_layout, &c->ch_layout)) < 0 || (e = av_frame_get_buffer(l->block, 0)) < 0) return e;
	}
	while (l->at < edge) {
		int64_t here = l->waitingAt + l->used;
		int have = l->waitingCount - l->used, n = BLOCK - l->filled;
		if (!ended && have <= 0) {
			e = nextSound(l);
			if (e == AVERROR_EOF) ended = 1; else if (e < 0) return e;
			continue;
		}
		if (!ended && here < l->at) { l->used += FFMIN(have, l->at - here); continue; }
		if (!l->filled && (e = av_frame_make_writable(l->block)) < 0) return e;
		l->block->nb_samples = BLOCK;
		uint8_t *to = l->block->data[0] + (size_t)l->filled * width;
		if (ended || here > l->at) { // a gap
			if (!ended) n = FFMIN(n, here - l->at);
			memset(to, 0, (size_t)n * width);
		} else {
			n = FFMIN(n, have);
			memcpy(to, l->waiting + (size_t)l->used * width, (size_t)n * width);
			l->used += n;
		}
		l->filled += n;
		l->at += n;
		if (l->filled == BLOCK && (e = sendBlock(l, l->at - BLOCK)) < 0) return e;
	}
	return 0;
}

// MARK: Packing a piece

static int packed(Lane *l) {
	AVFormatContext *f = NULL;
	AVDictionary *options = NULL;
	int e = avformat_alloc_output_context2(&f, NULL, "mp4", NULL);
	if (e < 0) return e;
	f->strict_std_compliance = FF_COMPLIANCE_UNOFFICIAL; // keeps Dolby Vision
	f->avoid_negative_ts = AVFMT_AVOID_NEG_TS_DISABLED;
	f->flags |= AVFMT_FLAG_BITEXACT;
	AVStream *s = avformat_new_stream(f, NULL);
	if (!s) { e = AVERROR(ENOMEM); goto out; }
	if ((e = avcodec_parameters_copy(s->codecpar, l->out)) < 0) goto out;
	s->time_base = l->outBase;
	s->sample_aspect_ratio = l->out->sample_aspect_ratio;
	if ((e = avio_open_dyn_buf(&f->pb)) < 0) goto out;
	av_dict_set(&options, "movflags", "frag_custom+delay_moov+default_base_moof+frag_discont+skip_trailer", 0);
	av_dict_set(&options, "use_editlist", "0", 0);
	av_dict_set_int(&options, l->sound ? "movie_timescale" : "video_track_timescale", l->sound ? 1000 : 90000, 0);
	if ((e = avformat_write_header(f, &options)) < 0) goto out;
	for (int i = 0; i < l->queued; i++) {
		AVPacket *p = l->queue[i];
		p->stream_index = 0;
		p->pos = -1;
		av_packet_rescale_ts(p, l->outBase, s->time_base);
		if ((e = av_write_frame(f, p)) < 0) goto out;
		av_packet_unref(p);
	}
	for (int i = 0; i < 2; i++) if ((e = av_write_frame(f, NULL)) < 0) goto out; // the head, then the piece
	e = 0;
out:
	av_dict_free(&options);
	if (f->pb) {
		av_free(l->made);
		l->made = NULL;
		l->madeSize = avio_close_dyn_buf(f->pb, &l->made);
		f->pb = NULL;
	}
	avformat_free_context(f);
	if (e < 0) return e;
	// The head ends where the first "moof" begins.
	l->headSize = 0;
	for (int64_t at = 0; at + 8 <= l->madeSize;) {
		const uint8_t *b = l->made + at;
		if (!memcmp(b + 4, "moof", 4)) { l->headSize = at; return 0; }
		int64_t size = AV_RB32(b);
		if (size < 8) break;
		at += size;
	}
	return AVERROR_INVALIDDATA;
}

int laneCut(Lane *l, double start, double end, int last, volatile int *stop) {
	l->stop = stop;
	l->in->interrupt_callback.opaque = (void *)stop;
	empty(l);
	int e = l->sound ? (l->copied ? copySound(l, start, end, last) : decodeSound(l, start, end, last))
		: (l->copied ? copyPicture(l, start, end, last) : pressPicture(l, start, end, last));
	if (e >= 0 && !l->queued) e = AVERROR_INVALIDDATA;
	if (e >= 0) e = packed(l);
	empty(l);
	l->next = e < 0 ? -1 : end;
	l->stop = NULL;
	l->in->interrupt_callback.opaque = NULL;
	return e < 0 ? e : 0;
}

void laneMade(Lane *l, const uint8_t **head, int *headSize, const uint8_t **piece, int *pieceSize) {
	*head = l->made;
	*headSize = l->headSize;
	*piece = l->made + l->headSize;
	*pieceSize = l->madeSize - l->headSize;
}
