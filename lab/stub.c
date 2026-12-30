#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#define T(s) return strdup(s)
void SanctuaryStart(char *c) {}
void SanctuaryStop(void) {}
char *SanctuaryStatus(void) { T("{\"phase\":\"off\",\"link\":\"\",\"url\":\"\",\"problem\":\"\",\"linked\":true,\"bytes\":0,\"watching\":0}"); }
char *SanctuaryLibrary(char *c) { T("[{\"id\":\"aa\",\"title\":\"Harbor Lights\",\"file\":\"Movies/film.mp4\",\"kind\":\"video\",\"ext\":\"mp4\",\"size\":2900000000,\"art\":false,\"small\":0,\"lightened\":true},{\"id\":\"cc\",\"title\":\"The Long Way Home\",\"file\":\"Movies/other.mkv\",\"kind\":\"video\",\"ext\":\"mkv\",\"size\":4640000000,\"art\":false,\"small\":0,\"lightened\":false},{\"id\":\"bb\",\"title\":\"A song\",\"file\":\"Music/song.mp3\",\"kind\":\"music\",\"ext\":\"mp3\",\"size\":5000000,\"art\":false,\"small\":0,\"lightened\":false}]"); }
void SanctuaryRename(char *c, char *i, char *t) {}
int SanctuaryKeepCaptions(char *c, char *i) { return 0; }
char *SanctuaryAsk(char *c, char *m, char *p, char *b) {
  fprintf(stderr, "ASK %s %s %s\n", m, p, b);
  if (!strcmp(p, "/api/library")) T("{\"code\":200,\"text\":\"{\\\"items\\\":[],\\\"positions\\\":{\\\"aa\\\":{\\\"at\\\":20,\\\"duration\\\":70,\\\"when\\\":1}}}\"}");
  if (!strcmp(p, "/api/choices") && !strcmp(m, "GET")) T("{\"code\":200,\"text\":\"{\\\"caption-auto\\\":true,\\\"caption-shift-aa-k1\\\":-1000}\"}");
  if (!strcmp(p, "/api/captions/aa")) T("{\"code\":200,\"text\":\"[{\\\"key\\\":\\\"k1\\\",\\\"name\\\":\\\"Harbor.Lights.1080p\\\",\\\"lang\\\":\\\"eng\\\",\\\"source\\\":\\\"found\\\",\\\"synced\\\":{\\\"scale\\\":1,\\\"shift\\\":2,\\\"sure\\\":true}}]\"}");
  if (!strcmp(p, "/captions/aa/k1")) T("{\"code\":200,\"text\":\"WEBVTT\\n\\n00:16:41.000 --> 00:16:45.000\\nWrong, too early\\n\\n00:17:00.000 --> 00:18:00.000\\n<i>The lights came on</i>\\nTom &amp; Anna saw them first.\\n\"}");
  T("{\"code\":204,\"text\":\"\"}");
}
void SanctuarySetPassword(char *s, char *p) {}
void SanctuaryNetworkChanged(char *i) {}
void SanctuaryReconnect(void) {}
void SanctuaryFree(char *t) { free(t); }
typedef int32_t (*SanctuaryEar)(char *, double, double, int32_t);
void SanctuarySetEar(SanctuaryEar e) {}
void SanctuaryHear(int32_t j, int16_t *s, int32_t c) {}
