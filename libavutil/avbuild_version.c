#include "config.h"
#include "libavutil/avbuild_version.h"

AVBUILD_EXPORT const char avbuild_version[] = AVBUILD_VERSION;

AVBUILD_EXPORT const char *avbuild_version_info(void)
{
    return avbuild_version;
}
