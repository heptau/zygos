#ifndef ZYGOS_SHELL_DARWIN_H
#define ZYGOS_SHELL_DARWIN_H

// Menu bar item. Everything runs on the main thread, whichever thread calls.
void zygos_tray_start(const char *openLabel, const char *quitLabel);
void zygos_tray_set_status(const char *status); // a disabled first line of the menu; "" hides it
void zygos_tray_stop(void);

// User notifications (UserNotifications framework). The first call asks the
// user for permission. A click on one calls zygosShellOpen.
void zygos_notify(const char *title, const char *body);

// Login item (SMAppService, macOS 13+). get: 1 on, 0 off, -1 unsupported.
int zygos_login_item_get(void);
// 1 ok; 0 failure with a malloc'd *outErr.
int zygos_login_item_set(int on, char **outErr);

#endif
