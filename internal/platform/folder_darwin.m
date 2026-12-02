#import "folder_darwin.h"
#import <Cocoa/Cocoa.h>
#import <string.h>

static unsigned char *copyBytes(NSData *data, int *outLen) {
	NSUInteger len = [data length];
	unsigned char *buf = (unsigned char *)malloc(len > 0 ? len : 1);
	memcpy(buf, [data bytes], len);
	*outLen = (int)len;
	return buf;
}

int zygos_pick_folder(const char *title, char **outPath, unsigned char **outBookmark, int *outBookmarkLen,
                      int *outCancelled, char **outErr) {
	NSString *panelTitle = [NSString stringWithUTF8String:title];
	__block int ok = 0;
	__block BOOL cancelled = NO;
	__block NSString *resultPath = nil;
	__block NSData *resultBookmark = nil;

	void (^pick)(void) = ^{
		@autoreleasepool {
			NSOpenPanel *panel = [NSOpenPanel openPanel];
			panel.title = panelTitle;
			panel.message = panelTitle;
			panel.canChooseFiles = NO;
			panel.canChooseDirectories = YES;
			panel.canCreateDirectories = YES;
			panel.allowsMultipleSelection = NO;
			[NSApp activateIgnoringOtherApps:YES];
			if ([panel runModal] != NSModalResponseOK || panel.URLs.firstObject == nil) {
				cancelled = YES;
				return;
			}
			NSURL *url = panel.URLs.firstObject;
			NSError *error = nil;
			// nil outside the App Sandbox: such a process keeps its access anyway.
			resultBookmark = [url bookmarkDataWithOptions:NSURLBookmarkCreationWithSecurityScope
						   includingResourceValuesForKeys:nil
											relativeToURL:nil
													error:&error];
			resultPath = url.path;
			ok = 1;
		}
	};
	if ([NSThread isMainThread]) {
		pick();
	} else {
		dispatch_sync(dispatch_get_main_queue(), pick);
	}

	if (cancelled) {
		*outCancelled = 1;
		return 0;
	}
	if (!ok) {
		if (outErr) *outErr = strdup("folder panel failed");
		return 0;
	}
	*outPath = strdup([resultPath UTF8String]);
	if (resultBookmark != nil) {
		*outBookmark = copyBytes(resultBookmark, outBookmarkLen);
	}
	return 1;
}

int zygos_resolve_bookmark(const unsigned char *data, int len, char **outPath, void **outHandle,
                           unsigned char **outRefreshed, int *outRefreshedLen, char **outErr) {
	@autoreleasepool {
		NSData *bookmark = [NSData dataWithBytes:data length:(NSUInteger)len];
		BOOL stale = NO;
		NSError *error = nil;
		NSURL *url = [NSURL URLByResolvingBookmarkData:bookmark
											   options:NSURLBookmarkResolutionWithSecurityScope
										 relativeToURL:nil
								   bookmarkDataIsStale:&stale
												 error:&error];
		if (url == nil) {
			if (outErr) *outErr = strdup([[error localizedDescription] UTF8String]);
			return 0;
		}
		if (![url startAccessingSecurityScopedResource]) {
			if (outErr) *outErr = strdup("startAccessingSecurityScopedResource failed");
			return 0;
		}
		*outPath = strdup([[url path] UTF8String]);
		if (stale) {
			NSData *fresh = [url bookmarkDataWithOptions:NSURLBookmarkCreationWithSecurityScope
						  includingResourceValuesForKeys:nil
										   relativeToURL:nil
												   error:nil];
			if (fresh != nil) {
				*outRefreshed = copyBytes(fresh, outRefreshedLen);
			}
		}
		// Keep this very NSURL alive: access is stopped on the same object it was started on.
		*outHandle = (void *)CFBridgingRetain(url);
		return 1;
	}
}

void zygos_release(void *handle) {
	if (handle == NULL) return;
	@autoreleasepool {
		NSURL *url = (NSURL *)CFBridgingRelease(handle);
		[url stopAccessingSecurityScopedResource];
	}
}

int zygos_bookmark_path(const char *path, unsigned char **outBookmark, int *outBookmarkLen, char **outErr) {
	@autoreleasepool {
		NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path] isDirectory:YES];
		NSError *error = nil;
		NSData *bookmark = [url bookmarkDataWithOptions:NSURLBookmarkCreationWithSecurityScope
						 includingResourceValuesForKeys:nil
										  relativeToURL:nil
												  error:&error];
		if (bookmark == nil) {
			if (outErr) *outErr = strdup([[error localizedDescription] UTF8String]);
			return 0;
		}
		*outBookmark = copyBytes(bookmark, outBookmarkLen);
		return 1;
	}
}
