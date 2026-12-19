#ifndef PERSONA_SCREEN_VIDEO_WS_FAST_MASK_H
#define PERSONA_SCREEN_VIDEO_WS_FAST_MASK_H

#include "napi/native_api.h"
#include <cstddef>
#include <cstdint>

namespace persona::screen_video {

void XorMaskInPlaceBytes(uint8_t* data, size_t length, const uint8_t maskKey[4]);
bool RegisterWsFastMask(napi_env env, napi_value exports);

}  // namespace persona::screen_video

#endif  // PERSONA_SCREEN_VIDEO_WS_FAST_MASK_H
