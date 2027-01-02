// The functions in Engine/main.go. Release every returned text with SanctuaryFree.
void SanctuaryStart(char *config);
void SanctuaryStop(void);
char *SanctuaryStatus(void);
char *SanctuaryLibrary(char *config);
void SanctuaryRename(char *config, char *id, char *title);
int SanctuaryKeepCaptions(char *config, char *id);
char *SanctuaryAsk(char *config, char *method, char *path, char *body);
void SanctuarySetPassword(char *secret, char *password);
void SanctuaryNetworkChanged(char *interfaceName);
void SanctuaryReconnect(void);
void SanctuaryFree(char *text);

// Auto sync: decodes part of a file's sound to 8000 mono samples a second, passes them to SanctuaryHear along with the
// job number, and returns 1 when done or 0 if it can't.
#include <stdint.h>
typedef int32_t (*SanctuaryEar)(char *path, double start, double length, int32_t job);
void SanctuarySetEar(SanctuaryEar ear);
void SanctuaryHear(int32_t job, int16_t *samples, int32_t count);

// Plays what Apple's player can't open. See Engine/reel/reel.h, which has the same two structs.
char *SanctuaryReelOpen(char *config, char *id, char *path, int av1, char *captions);
void SanctuaryReelClose(void);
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
	int32_t codec; // 0 for HEVC
} SanctuaryPress;

void SanctuarySetPress(void *press);
void SanctuaryPressed(void *lane, void *data, int32_t size, int64_t time, int32_t fresh, void *extra, int32_t extraSize);
