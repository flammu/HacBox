//go:build cgo

#import "../../internal/mactun/signing_darwin.h"
#import <SystemConfiguration/SystemConfiguration.h>
#import <xpc/xpc.h>
#include <mach-o/dyld.h>
#include <unistd.h>
#include "_cgo_export.h"

static xpc_connection_t listener;

// Resolve from the actual launchd binary, independent of arguments, current
// working directory or a user's environment.
static NSString *corePath(void) {
    char path[PATH_MAX];
    uint32_t size = sizeof(path);
    if (_NSGetExecutablePath(path, &size)) return nil;
    NSString *exe = [NSString stringWithUTF8String:path].stringByResolvingSymlinksInPath;
    NSString *suffix = @"/" HB_TUN_HELPER;
    if (![exe hasSuffix:suffix]) return nil;
    return [[exe substringToIndex:exe.length-suffix.length] stringByAppendingPathComponent:HB_TUN_CORE];
}

static BOOL activeConsoleUser(xpc_connection_t peer) {
    uid_t uid = (uid_t)-1;
    CFStringRef user = SCDynamicStoreCopyConsoleUser(NULL, &uid, NULL);
    if (!user) return NO;
    CFRelease(user);
    return uid != 0 && uid != (uid_t)-1 && uid == xpc_connection_get_euid(peer);
}

bool hb_tun_listen(int version, int release, int maxPayload) {
    @autoreleasepool {
        NSString *req = HBPeerRequirement(HBSigningTeam(HB_TUN_HELPER_ID), HB_TUN_CORE_ID, corePath());
        if (!req) return false;
        dispatch_queue_t queue = dispatch_queue_create(HB_TUN_LABEL, DISPATCH_QUEUE_SERIAL);
        listener = xpc_connection_create_mach_service(HB_TUN_LABEL, queue, XPC_CONNECTION_MACH_SERVICE_LISTENER);
        if (!listener) return false;
        __block uint64_t nextPeer = 0;
        xpc_connection_set_event_handler(listener, ^(xpc_object_t incoming) {
            if (xpc_get_type(incoming) != XPC_TYPE_CONNECTION) return;
            xpc_connection_t peer = incoming;
            if (xpc_connection_set_peer_code_signing_requirement(peer, req.UTF8String)) {
                xpc_connection_cancel(peer);
                return;
            }
            uint64_t session = ++nextPeer;
            xpc_connection_set_target_queue(peer, queue);
            xpc_connection_set_event_handler(peer, ^(xpc_object_t msg) {
                @autoreleasepool {
                    int fd = -1;
                    if (xpc_get_type(msg) == XPC_TYPE_ERROR) {
                        free(hbTunRequest(session, release, NULL, 0, &fd));
                        return;
                    }
                    if (xpc_get_type(msg) != XPC_TYPE_DICTIONARY) return;
                    xpc_object_t reply = xpc_dictionary_create_reply(msg);
                    if (!reply) return;
                    xpc_connection_t sender = xpc_dictionary_get_remote_connection(msg);
                    int64_t op = xpc_dictionary_get_int64(msg, "operation");
                    size_t length = 0;
                    const void *data = xpc_dictionary_get_data(msg, "config", &length);
                    if (!activeConsoleUser(sender)) {
                        free(hbTunRequest(session, release, NULL, 0, &fd));
                        xpc_dictionary_set_string(reply, "error", "HacBox TUN requires the active console user");
                    } else if (op <= 0 || op > INT_MAX || length > (size_t)maxPayload ||
                               xpc_dictionary_get_int64(msg, "version") != version) {
                        xpc_dictionary_set_string(reply, "error", "incompatible TUN request");
                    } else {
                        char *error = hbTunRequest(session, (int)op, (void *)data, (int)length, &fd);
                        if (error) {
                            xpc_dictionary_set_string(reply, "error", error);
                            free(error);
                        } else {
                            xpc_dictionary_set_int64(reply, "version", version);
                            xpc_dictionary_set_int64(reply, "operation", op);
                            if (fd >= 0) xpc_dictionary_set_fd(reply, "tunnel", fd);
                        }
                    }
                    xpc_connection_send_message(sender, reply);
                }
            });
            xpc_connection_resume(peer);
        });
        xpc_connection_resume(listener);
        return true;
    }
}
