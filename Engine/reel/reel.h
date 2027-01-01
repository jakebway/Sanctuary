// Turns any video file into short MP4 pieces that Apple's player understands. What it can play goes in untouched;
// the rest is decoded with FFmpeg, and the iPhone's video chip packs the picture again (the "press", lent by Swift).
#include <stdint.h>

// The press. See Sanctuary/Core/Press.swift. It gets frames in order and hands each packed one to SanctuaryPressed.
typedef struct {
	int32_t width, height, deep; // deep: 10 bits (P010), otherwise NV12
	int32_t full, primaries, transfer, matrix; // the numbers of the H.273 standard, 2 = unknown
	double fps;
} SanctuaryFormat;
typedef struct {
	void *(*open)(const SanctuaryFormat *format, void *lane);
	// Times are in 1/90000 s. fresh: this one must be complete in itself.
	int32_t (*frame)(void *press, const uint8_t *y, int32_t yRow, const uint8_t *uv, int32_t uvRow, int64_t time, int32_t fresh);
	int32_t (*finish)(void *press); // waits until every frame is out
	void (*close)(void *press);
	int32_t codec; // 0 for HEVC. Only the tests use another.
} SanctuaryPress;

typedef struct {
	int index, copied, channels, chosen;
	char language[16], title[96], codec[32];
} ReelSound;

typedef struct {
	double length;
	int video; // stream number or -1
	int copied; // the picture goes in untouched
	int width, height, transfer, profile, level;
	int dolby; // Dolby Vision that can't be shown as anything else
	double fps;
	char codec[32];
	int sounds;
	ReelSound sound[32];
	int marks; // places where the picture can start
	double *mark;
} ReelInfo;

typedef struct Lane Lane;

// Returns 0 or an FFmpeg error. Free the marks with free().
int reelLook(const char *path, int av1, ReelInfo *info, volatile int *stop);
void reelExplain(int error, char *text, int size);

// A lane makes the pieces of one picture or sound track. Use it from one thread at a time.
Lane *laneOpen(const char *path, const ReelInfo *info, int stream, int copied, const SanctuaryPress *press, int *error);
// Makes the piece from start to end (seconds). Asking for the piece right after the last one is the quick way.
int laneCut(Lane *lane, double start, double end, int last, volatile int *stop);
// What was made: the head (the same for every piece) and the piece itself. Valid until the next laneCut.
void laneMade(Lane *lane, const uint8_t **head, int *headSize, const uint8_t **piece, int *pieceSize);
void laneClose(Lane *lane);
void lanePressed(void *lane, const uint8_t *data, int32_t size, int64_t time, int32_t fresh, const uint8_t *extra, int32_t extraSize);
