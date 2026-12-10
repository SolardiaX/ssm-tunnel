// Launch at login with SMAppService (macOS 13+).
int ssmtLoginItemStatus(void);                  // 0 off, 1 on, 2 needs approval, 3 unavailable
int ssmtLoginItemSet(int enable, char **error); // 0 on success; error is malloc'ed
void ssmtOpenLoginItems(void);
