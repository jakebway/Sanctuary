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
