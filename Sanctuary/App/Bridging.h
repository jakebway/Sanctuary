// The functions in Engine/main.go. Release every returned text with SanctuaryFree.
void SanctuaryStart(char *config);
void SanctuaryStop(void);
char *SanctuaryStatus(void);
char *SanctuaryLibrary(char *config);
void SanctuaryRename(char *config, char *id, char *title);
void SanctuarySetPassword(char *secret, char *password);
void SanctuaryNetworkChanged(char *interfaceName);
void SanctuaryReconnect(void);
void SanctuaryFree(char *text);
