#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>
#include <string.h>
#include "login_darwin.h"

int ssmtLoginItemStatus(void) {
    if (@available(macOS 13.0, *)) {
        switch (SMAppService.mainAppService.status) {
        case SMAppServiceStatusEnabled: return 1;
        case SMAppServiceStatusRequiresApproval: return 2;
        default: return 0; // not registered, or not found (not yet in a place macOS knows): off
        }
    }
    return 3;
}

int ssmtLoginItemSet(int enable, char **error) {
    if (@available(macOS 13.0, *)) {
        NSError *err = nil;
        BOOL ok = enable ? [SMAppService.mainAppService registerAndReturnError:&err]
                         : [SMAppService.mainAppService unregisterAndReturnError:&err];
        if (ok) return 0;
        *error = strdup((err.localizedDescription ?: @"failed").UTF8String);
        return 1;
    }
    *error = strdup("needs macOS 13");
    return 1;
}

void ssmtOpenLoginItems(void) {
    if (@available(macOS 13.0, *)) [SMAppService openSystemSettingsLoginItems];
}
