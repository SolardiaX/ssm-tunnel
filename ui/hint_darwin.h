// Operation hints under the tray icon and system notifications on macOS (hint_darwin.m); the logic is in hints.go.

// ssmtHintShow shows or replaces the hint described by json: {"style","title","detail","actions":[...],"more",
// "closable","progress"}. Its buttons call back ssmtGoHintAction with their index, the close button with -1.
void ssmtHintShow(const char *json);
void ssmtHintHide(void);

// Notifications. ssmtNotifySetup asks for permission and registers the action buttons' titles (json: action ->
// title); call it again when the language changes. ssmtNotifyPost answers ssmtGoNotifyPosted(token, ok): ok 0 when
// notifications are unavailable (off, or no app bundle), and the caller shows a hint instead.
void ssmtNotifySetup(const char *titles);
void ssmtNotifyPost(long long token, const char *title, const char *body, const char *action, const char *tunnel,
                    const char *profile);
void ssmtNotifyCheck(void);
