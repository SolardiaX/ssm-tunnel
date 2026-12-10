// The macOS tray: an NSStatusItem with a native NSMenu built from the JSON model in menu.go.
#include <stdint.h>

void ssmtTrayStart(void);
// ssmtTraySetMenu shows the menu described by json (menu.go). While the menu is open it only updates the open menu in
// place, which needs the same shape (items, separators, submenus); it returns 0 when it could not, and the caller
// tries again once the menu has closed.
int ssmtTraySetMenu(const char *json);
// ssmtTraySetIcon: state 0 idle, 1 connected, 2 working (phase moves the dots), 3 copied, 4 the core is down.
void ssmtTraySetIcon(int state, int phase);
// ssmtTrayOpen opens the menu as a click would (test hook).
void ssmtTrayOpen(void);

// ssmtTrayShot captures the menu (or the submenu at the path sub of title prefixes) to out, then exits (test hook).
void ssmtTrayShot(const char *out, const char *sub);
