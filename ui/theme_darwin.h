// System colors and the app icon for Viva windows, so they look like AppKit windows.
#define SSMT_COLORS 14
// out: SSMT_COLORS × RGBA in sRGB, for the current appearance; returns 1 when it is dark.
int ssmtSystemColors(double *out);
// The app icon at size×size pixels as premultiplied BGRA (size*size*4 bytes); 0 when there is none.
int ssmtAppIcon(unsigned char *out, int size);
// Puts the system window-background material (with the desktop tint) behind the content of the windows titled title.
void ssmtWindowMaterial(const char *title);
// A native alert (NSAlert, run modally): returns 1 for ok. cancel may be NULL (one button).
int ssmtAlert(const char *title, const char *body, const char *ok, const char *cancel);
// An SF Symbol drawn in color into a px×px premultiplied BGRA buffer, centered; 0 when there is no such symbol.
int ssmtSymbol(const char *name, double points, double r, double g, double b, double a, unsigned char *out, int px);
