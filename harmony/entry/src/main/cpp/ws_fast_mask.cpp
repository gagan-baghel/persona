#include "ws_fast_mask.h"

#include <cstring>

namespace persona::screen_video {
namespace {

size_t TypedArrayElementSize(napi_typedarray_type type) {
  switch (type) {
    case napi_int8_array:
    case napi_uint8_array:
    case napi_uint8_clamped_array:
      return 1;
    case napi_int16_array:
    case napi_uint16_array:
      return 2;
    case napi_int32_array:
    case napi_uint32_array:
    case napi_float32_array:
      return 4;
    case napi_float64_array:
    case napi_bigint64_array:
    case napi_biguint64_array:
      return 8;
    default:
      return 0;
  }
}

napi_value XorMaskInPlace(napi_env env, napi_callback_info info) {
  size_t argc = 2;
  napi_value args[2] = {nullptr, nullptr};
  if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc != 2) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "xorMaskInPlace requires (buffer, maskKey)");
    return nullptr;
  }

  bool isMaskTypedArray = false;
  if (napi_is_typedarray(env, args[1], &isMaskTypedArray) != napi_ok || !isMaskTypedArray) {
    napi_throw_type_error(env, "ERR_INVALID_MASK_KEY", "maskKey must be a 4-byte Uint8Array");
    return nullptr;
  }

  napi_typedarray_type maskType = napi_uint8_array;
  size_t maskLength = 0;
  void* maskPtr = nullptr;
  napi_value maskArrayBuffer = nullptr;
  size_t maskOffset = 0;
  if (napi_get_typedarray_info(env, args[1], &maskType, &maskLength, &maskPtr, &maskArrayBuffer, &maskOffset) != napi_ok ||
      (maskType != napi_uint8_array && maskType != napi_uint8_clamped_array) ||
      maskLength != 4 || !maskPtr) {
    napi_throw_range_error(env, "ERR_INVALID_MASK_KEY", "maskKey must have length 4");
    return nullptr;
  }

  bool isMaskDetached = false;
  if (maskArrayBuffer &&
      napi_is_detached_arraybuffer(env, maskArrayBuffer, &isMaskDetached) == napi_ok &&
      isMaskDetached) {
    napi_throw_type_error(env, "ERR_DETACHED_BUFFER", "maskKey backing ArrayBuffer is detached");
    return nullptr;
  }

  // Copy key onto stack before mutating target buffer in case maskKey aliases the same ArrayBuffer.
  uint8_t keyCopy[4] = {0, 0, 0, 0};
  std::memcpy(keyCopy, maskPtr, sizeof(keyCopy));

  void* data = nullptr;
  size_t byteLength = 0;

  bool isArrayBuffer = false;
  if (napi_is_arraybuffer(env, args[0], &isArrayBuffer) == napi_ok && isArrayBuffer) {
    bool isDetached = false;
    if (napi_is_detached_arraybuffer(env, args[0], &isDetached) != napi_ok || isDetached) {
      napi_throw_type_error(env, "ERR_DETACHED_BUFFER", "buffer ArrayBuffer is detached");
      return nullptr;
    }
    if (napi_get_arraybuffer_info(env, args[0], &data, &byteLength) != napi_ok) {
      napi_throw_error(env, "ERR_INVALID_BUFFER", "failed to inspect ArrayBuffer");
      return nullptr;
    }
  } else {
    bool isBufferTypedArray = false;
    if (napi_is_typedarray(env, args[0], &isBufferTypedArray) != napi_ok || !isBufferTypedArray) {
      napi_throw_type_error(env, "ERR_INVALID_BUFFER", "buffer must be an ArrayBuffer or TypedArray");
      return nullptr;
    }
    napi_typedarray_type bufType = napi_uint8_array;
    size_t elemCount = 0;
    napi_value backing = nullptr;
    size_t elemOffset = 0;
    if (napi_get_typedarray_info(env, args[0], &bufType, &elemCount, &data, &backing, &elemOffset) != napi_ok) {
      napi_throw_error(env, "ERR_INVALID_BUFFER", "failed to inspect TypedArray");
      return nullptr;
    }
    bool isDetached = false;
    if (backing && napi_is_detached_arraybuffer(env, backing, &isDetached) == napi_ok && isDetached) {
      napi_throw_type_error(env, "ERR_DETACHED_BUFFER", "TypedArray backing ArrayBuffer is detached");
      return nullptr;
    }
    size_t elemSize = TypedArrayElementSize(bufType);
    if (elemSize == 0) {
      napi_throw_type_error(env, "ERR_INVALID_BUFFER", "unsupported TypedArray type");
      return nullptr;
    }
    byteLength = elemCount * elemSize;
  }

  if (byteLength > 0 && data != nullptr) {
    XorMaskInPlaceBytes(static_cast<uint8_t*>(data), byteLength, keyCopy);
  }

  napi_value undef = nullptr;
  napi_get_undefined(env, &undef);
  return undef;
}

}  // namespace

void XorMaskInPlaceBytes(uint8_t* data, size_t length, const uint8_t maskKey[4]) {
  if (data == nullptr || length == 0) {
    return;
  }

  size_t i = 0;
  // Align cursor to an 8-byte boundary while tracking the 4-byte mask phase via (i & 3).
  while (i < length && (reinterpret_cast<uintptr_t>(data + i) & 7U) != 0U) {
    data[i] ^= maskKey[i & 3U];
    ++i;
  }

  if (length - i >= 8U) {
    uint8_t rotated[8];
    for (size_t k = 0; k < 8U; ++k) {
      rotated[k] = maskKey[(i + k) & 3U];
    }
    uint64_t mask64 = 0;
    std::memcpy(&mask64, rotated, sizeof(mask64));

    while (i + 32U <= length) {
      uint64_t w0 = 0;
      uint64_t w1 = 0;
      uint64_t w2 = 0;
      uint64_t w3 = 0;
      std::memcpy(&w0, data + i, 8U);
      std::memcpy(&w1, data + i + 8U, 8U);
      std::memcpy(&w2, data + i + 16U, 8U);
      std::memcpy(&w3, data + i + 24U, 8U);
      w0 ^= mask64;
      w1 ^= mask64;
      w2 ^= mask64;
      w3 ^= mask64;
      std::memcpy(data + i, &w0, 8U);
      std::memcpy(data + i + 8U, &w1, 8U);
      std::memcpy(data + i + 16U, &w2, 8U);
      std::memcpy(data + i + 24U, &w3, 8U);
      i += 32U;
    }

    while (i + 8U <= length) {
      uint64_t word = 0;
      std::memcpy(&word, data + i, 8U);
      word ^= mask64;
      std::memcpy(data + i, &word, 8U);
      i += 8U;
    }
  }

  while (i < length) {
    data[i] ^= maskKey[i & 3U];
    ++i;
  }
}

bool RegisterWsFastMask(napi_env env, napi_value exports) {
  napi_property_descriptor desc = {
    "xorMaskInPlace",
    nullptr,
    XorMaskInPlace,
    nullptr,
    nullptr,
    nullptr,
    napi_default,
    nullptr
  };
  return napi_define_properties(env, exports, 1, &desc) == napi_ok;
}

}  // namespace persona::screen_video
