#ifndef ZYGOS_FOLDER_DARWIN_H
#define ZYGOS_FOLDER_DARWIN_H

// Shows the native folder panel and, on a pick, creates a security-scoped
// bookmark from the very NSURL object the panel returned. (A bookmark made
// from an NSURL rebuilt from the path string looks valid but carries no
// sandbox grant, so it would not restore access after a restart.)
// Runs the panel on the main thread, whichever thread calls.
//
// Returns 1 on a pick: *outPath is a malloc'd UTF-8 path, *outBookmark /
// *outBookmarkLen malloc'd bookmark data (NULL / 0 when the process is not
// sandboxed and no security-scoped bookmark can exist; the path alone then
// suffices). Returns 0 with *outCancelled = 1 on cancel, or with a malloc'd
// *outErr on failure. The caller frees everything.
int zygos_pick_folder(const char *title, char **outPath, unsigned char **outBookmark, int *outBookmarkLen,
                      int *outCancelled, char **outErr);

// Resolves saved bookmark data and starts security-scoped access. On success
// returns 1 with a malloc'd *outPath and an opaque *outHandle that must be
// passed to zygos_release exactly once when done. If the bookmark was stale
// and could be refreshed, *outRefreshed / *outRefreshedLen carry new data
// (malloc'd) to persist. On failure returns 0 with a malloc'd *outErr.
int zygos_resolve_bookmark(const unsigned char *data, int len, char **outPath, void **outHandle,
                           unsigned char **outRefreshed, int *outRefreshedLen, char **outErr);

// Stops the access started by zygos_resolve_bookmark and frees the handle.
void zygos_release(void *handle);

// Creates a security-scoped bookmark for a path (used by tests; a sandboxed
// app can bookmark only what it was given access to).
int zygos_bookmark_path(const char *path, unsigned char **outBookmark, int *outBookmarkLen, char **outErr);

#endif
