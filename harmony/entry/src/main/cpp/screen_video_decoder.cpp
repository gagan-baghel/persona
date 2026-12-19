#include "napi/native_api.h"
#include "ws_fast_mask.h"

#include <hilog/log.h>
#include <multimedia/player_framework/native_avbuffer.h>
#include <multimedia/player_framework/native_avbuffer_info.h>
#include <multimedia/player_framework/native_avcapability.h>
#include <multimedia/player_framework/native_avcodec_base.h>
#include <multimedia/player_framework/native_avcodec_videodecoder.h>
#include <multimedia/player_framework/native_averrors.h>
#include <multimedia/player_framework/native_avformat.h>
#include <native_window/external_window.h>

#include <algorithm>
#include <atomic>
#include <cctype>
#include <chrono>
#include <cmath>
#include <condition_variable>
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <deque>
#include <memory>
#include <mutex>
#include <string>
#include <unordered_map>
#include <vector>

#undef LOG_DOMAIN
#undef LOG_TAG
#define LOG_DOMAIN 0x3200
#define LOG_TAG "PersonaScreenVideo"

namespace persona::screen_video {
namespace {

constexpr size_t kMaxQueuedInputBuffers = 64;
constexpr int32_t kMinVideoDim = 16;
constexpr int32_t kMaxVideoDim = 8192;
constexpr int32_t kFeedWaitTimeoutMs = 25;
constexpr int32_t kDestroyCallbackDrainMs = 500;

struct InputBufferSlot {
  uint32_t index = 0;
  OH_AVBuffer* buffer = nullptr;
};

struct DecoderSession {
  uintptr_t handle = 0;
  OH_AVCodec* codec = nullptr;
  OHNativeWindow* window = nullptr;
  std::string mime;
  std::string codecName;
  int32_t configuredWidth = 0;
  int32_t configuredHeight = 0;

  // controlMutex serializes JS control calls (feed/flush/destroy) and is NEVER acquired in AVCodec callbacks.
  std::mutex controlMutex;
  // queueMutex protects availableInputs and callbackCv waits; NEVER held across OH_VideoDecoder_* API calls.
  std::mutex queueMutex;
  std::condition_variable inputCv;
  std::condition_variable callbackCv;

  std::deque<InputBufferSlot> availableInputs;
  std::atomic<bool> closing{false};
  std::atomic<bool> flushing{false};
  std::atomic<int32_t> activeCallbacks{0};

  std::atomic<uint64_t> framesSubmitted{0};
  std::atomic<uint64_t> framesRendered{0};
  std::atomic<uint64_t> bytesSubmitted{0};
  std::atomic<uint64_t> droppedFrames{0};
  std::atomic<uint64_t> decodeErrors{0};
  std::atomic<uint64_t> eosCount{0};
  std::atomic<uint64_t> streamChanges{0};
  std::atomic<int32_t> lastError{0};
  std::atomic<int32_t> outputWidth{0};
  std::atomic<int32_t> outputHeight{0};
};

std::mutex g_registryMutex;
std::unordered_map<uintptr_t, std::shared_ptr<DecoderSession>> g_sessions;
std::atomic<uintptr_t> g_nextHandle{1};

struct CallbackGuard {
  std::shared_ptr<DecoderSession> session;
  ~CallbackGuard() {
    if (session) {
      if (session->activeCallbacks.fetch_sub(1, std::memory_order_acq_rel) == 1) {
        std::lock_guard<std::mutex> lock(session->queueMutex);
        session->callbackCv.notify_all();
      }
    }
  }
};

std::shared_ptr<DecoderSession> AcquireSessionForCallback(void* userData) {
  if (!userData) {
    return nullptr;
  }
  const uintptr_t handle = reinterpret_cast<uintptr_t>(userData);
  std::lock_guard<std::mutex> lock(g_registryMutex);
  auto it = g_sessions.find(handle);
  if (it == g_sessions.end() || !it->second) {
    return nullptr;
  }
  if (it->second->closing.load(std::memory_order_acquire)) {
    return nullptr;
  }
  it->second->activeCallbacks.fetch_add(1, std::memory_order_acq_rel);
  return it->second;
}

std::shared_ptr<DecoderSession> LookupSession(uintptr_t handle) {
  if (handle == 0) {
    return nullptr;
  }
  std::lock_guard<std::mutex> lock(g_registryMutex);
  auto it = g_sessions.find(handle);
  return it != g_sessions.end() ? it->second : nullptr;
}

void OnCodecError(OH_AVCodec* codec, int32_t errorCode, void* userData) {
  CallbackGuard guard{AcquireSessionForCallback(userData)};
  if (!guard.session || guard.session->codec != codec ||
      guard.session->closing.load(std::memory_order_acquire)) {
    return;
  }
  guard.session->lastError.store(errorCode, std::memory_order_release);
  guard.session->decodeErrors.fetch_add(1, std::memory_order_relaxed);
  guard.session->inputCv.notify_all();
  OH_LOG_ERROR(LOG_APP, "VideoDecoder error handle=%{public}zu code=%{public}d",
               static_cast<size_t>(guard.session->handle), errorCode);
}

void OnStreamChanged(OH_AVCodec* codec, OH_AVFormat* format, void* userData) {
  CallbackGuard guard{AcquireSessionForCallback(userData)};
  if (!guard.session || guard.session->codec != codec || !format ||
      guard.session->closing.load(std::memory_order_acquire)) {
    return;
  }
  int32_t width = 0;
  int32_t height = 0;
  if (!OH_AVFormat_GetIntValue(format, OH_MD_KEY_VIDEO_PIC_WIDTH, &width)) {
    OH_AVFormat_GetIntValue(format, OH_MD_KEY_WIDTH, &width);
  }
  if (!OH_AVFormat_GetIntValue(format, OH_MD_KEY_VIDEO_PIC_HEIGHT, &height)) {
    OH_AVFormat_GetIntValue(format, OH_MD_KEY_HEIGHT, &height);
  }
  if (width > 0) {
    guard.session->outputWidth.store(width, std::memory_order_release);
  }
  if (height > 0) {
    guard.session->outputHeight.store(height, std::memory_order_release);
  }
  guard.session->streamChanges.fetch_add(1, std::memory_order_relaxed);
}

void OnNeedInputBuffer(OH_AVCodec* codec, uint32_t index, OH_AVBuffer* buffer, void* userData) {
  CallbackGuard guard{AcquireSessionForCallback(userData)};
  if (!guard.session || guard.session->codec != codec || !buffer) {
    return;
  }
  if (guard.session->closing.load(std::memory_order_acquire) ||
      guard.session->flushing.load(std::memory_order_acquire)) {
    return;
  }
  {
    std::lock_guard<std::mutex> lock(guard.session->queueMutex);
    if (guard.session->closing.load(std::memory_order_acquire) ||
        guard.session->flushing.load(std::memory_order_acquire)) {
      return;
    }
    if (guard.session->availableInputs.size() < kMaxQueuedInputBuffers) {
      guard.session->availableInputs.push_back(InputBufferSlot{index, buffer});
    } else {
      OH_LOG_WARN(LOG_APP, "Input buffer queue full (%{public}zu), dropping slot %{public}u",
                  guard.session->availableInputs.size(), index);
    }
  }
  guard.session->inputCv.notify_one();
}

void OnNewOutputBuffer(OH_AVCodec* codec, uint32_t index, OH_AVBuffer* buffer, void* userData) {
  CallbackGuard guard{AcquireSessionForCallback(userData)};
  if (!guard.session || guard.session->codec != codec ||
      guard.session->closing.load(std::memory_order_acquire)) {
    return;
  }
  if (guard.session->flushing.load(std::memory_order_acquire)) {
    OH_VideoDecoder_FreeOutputBuffer(codec, index);
    return;
  }

  OH_AVCodecBufferAttr attr{};
  bool isEos = false;
  if (buffer && OH_AVBuffer_GetBufferAttr(buffer, &attr) == AV_ERR_OK) {
    isEos = (attr.flags & AVCODEC_BUFFER_FLAGS_EOS) != 0;
  }

  if (isEos) {
    guard.session->eosCount.fetch_add(1, std::memory_order_relaxed);
    OH_VideoDecoder_FreeOutputBuffer(codec, index);
    return;
  }

  const OH_AVErrCode err = OH_VideoDecoder_RenderOutputBuffer(codec, index);
  if (err == AV_ERR_OK) {
    guard.session->framesRendered.fetch_add(1, std::memory_order_relaxed);
  } else if (!guard.session->closing.load(std::memory_order_acquire)) {
    guard.session->lastError.store(static_cast<int32_t>(err), std::memory_order_release);
    guard.session->decodeErrors.fetch_add(1, std::memory_order_relaxed);
  }
}

bool ReadUtf8String(napi_env env, napi_value value, std::string& out, size_t maxLen) {
  napi_valuetype type = napi_undefined;
  if (napi_typeof(env, value, &type) != napi_ok || type != napi_string) {
    return false;
  }
  size_t len = 0;
  if (napi_get_value_string_utf8(env, value, nullptr, 0, &len) != napi_ok || len > maxLen) {
    return false;
  }
  std::string buf(len, '\0');
  size_t written = 0;
  if (napi_get_value_string_utf8(env, value, buf.data(), len + 1, &written) != napi_ok || written != len) {
    return false;
  }
  out = std::move(buf);
  return out.find('\0') == std::string::npos;
}

bool ReadInt32(napi_env env, napi_value value, int32_t& out) {
  napi_valuetype type = napi_undefined;
  if (napi_typeof(env, value, &type) != napi_ok || type != napi_number) {
    return false;
  }
  double num = 0.0;
  if (napi_get_value_double(env, value, &num) != napi_ok || !std::isfinite(num) ||
      std::floor(num) != num || num < INT32_MIN || num > INT32_MAX) {
    return false;
  }
  out = static_cast<int32_t>(num);
  return true;
}

bool ReadInt64(napi_env env, napi_value value, int64_t& out) {
  napi_valuetype type = napi_undefined;
  if (napi_typeof(env, value, &type) != napi_ok || type != napi_number) {
    return false;
  }
  double num = 0.0;
  if (napi_get_value_double(env, value, &num) != napi_ok || !std::isfinite(num) ||
      std::floor(num) != num || num < -9007199254740991.0 || num > 9007199254740991.0) {
    return false;
  }
  int64_t val = 0;
  if (napi_get_value_int64(env, value, &val) != napi_ok) {
    return false;
  }
  out = val;
  return true;
}

bool ReadHandle(napi_env env, napi_value value, uintptr_t& out) {
  napi_valuetype type = napi_undefined;
  if (napi_typeof(env, value, &type) != napi_ok || type != napi_number) {
    return false;
  }
  double num = 0.0;
  if (napi_get_value_double(env, value, &num) != napi_ok || !std::isfinite(num) ||
      std::floor(num) != num || num <= 0.0 || num > 9007199254740991.0) {
    return false;
  }
  out = static_cast<uintptr_t>(static_cast<uint64_t>(num));
  return true;
}

bool ParseSurfaceId(napi_env env, napi_value value, uint64_t& out) {
  napi_valuetype type = napi_undefined;
  if (napi_typeof(env, value, &type) != napi_ok) {
    return false;
  }
  if (type == napi_number) {
    double num = 0.0;
    if (napi_get_value_double(env, value, &num) != napi_ok || !std::isfinite(num) ||
        std::floor(num) != num || num <= 0.0 || num > 9007199254740991.0) {
      return false;
    }
    out = static_cast<uint64_t>(num);
    return true;
  }
  if (type != napi_string) {
    return false;
  }
  std::string text;
  if (!ReadUtf8String(env, value, text, 32) || text.empty()) {
    return false;
  }
  uint64_t parsed = 0;
  for (char ch : text) {
    if (ch < '0' || ch > '9') {
      return false;
    }
    const uint64_t digit = static_cast<uint64_t>(ch - '0');
    if (parsed > (UINT64_MAX - digit) / 10ULL) {
      return false;
    }
    parsed = parsed * 10ULL + digit;
  }
  if (parsed == 0ULL) {
    return false;
  }
  out = parsed;
  return true;
}

const char* ResolveMimeType(const std::string& rawCodec) {
  std::string lower;
  lower.reserve(rawCodec.size());
  for (char ch : rawCodec) {
    lower.push_back(static_cast<char>(std::tolower(static_cast<unsigned char>(ch))));
  }
  if (lower == "hevc" || lower == "h265" || lower == "video/hevc") {
    return OH_AVCODEC_MIMETYPE_VIDEO_HEVC;
  }
  if (lower == "avc" || lower == "h264" || lower == "video/avc") {
    return OH_AVCODEC_MIMETYPE_VIDEO_AVC;
  }
  return nullptr;
}

void SetBoolProperty(napi_env env, napi_value obj, const char* key, bool value) {
  napi_value v = nullptr;
  if (napi_get_boolean(env, value, &v) == napi_ok) {
    napi_set_named_property(env, obj, key, v);
  }
}

void SetStringProperty(napi_env env, napi_value obj, const char* key, const char* value) {
  napi_value v = nullptr;
  if (napi_create_string_utf8(env, value ? value : "", NAPI_AUTO_LENGTH, &v) == napi_ok) {
    napi_set_named_property(env, obj, key, v);
  }
}

void SetNumberProperty(napi_env env, napi_value obj, const char* key, double value) {
  napi_value v = nullptr;
  if (napi_create_double(env, value, &v) == napi_ok) {
    napi_set_named_property(env, obj, key, v);
  }
}

bool ExtractBinaryPayload(napi_env env, napi_value value, const uint8_t*& outPtr, size_t& outLen, bool& outDetached) {
  outDetached = false;
  bool isArrayBuffer = false;
  if (napi_is_arraybuffer(env, value, &isArrayBuffer) == napi_ok && isArrayBuffer) {
    bool isDetached = false;
    if (napi_is_detached_arraybuffer(env, value, &isDetached) != napi_ok || isDetached) {
      outDetached = true;
      return false;
    }
    void* raw = nullptr;
    if (napi_get_arraybuffer_info(env, value, &raw, &outLen) != napi_ok) {
      return false;
    }
    if (outLen > static_cast<size_t>(INT32_MAX) || (outLen > 0 && raw == nullptr)) {
      return false;
    }
    outPtr = static_cast<const uint8_t*>(raw);
    return true;
  }
  bool isTypedArray = false;
  if (napi_is_typedarray(env, value, &isTypedArray) == napi_ok && isTypedArray) {
    napi_typedarray_type taType = napi_uint8_array;
    size_t elemCount = 0;
    void* raw = nullptr;
    napi_value backing = nullptr;
    size_t offset = 0;
    if (napi_get_typedarray_info(env, value, &taType, &elemCount, &raw, &backing, &offset) != napi_ok) {
      return false;
    }
    bool isDetached = false;
    if (backing && napi_is_detached_arraybuffer(env, backing, &isDetached) == napi_ok && isDetached) {
      outDetached = true;
      return false;
    }
    size_t elemSize = 0;
    switch (taType) {
      case napi_int8_array:
      case napi_uint8_array:
      case napi_uint8_clamped_array:
        elemSize = 1;
        break;
      case napi_int16_array:
      case napi_uint16_array:
        elemSize = 2;
        break;
      case napi_int32_array:
      case napi_uint32_array:
      case napi_float32_array:
        elemSize = 4;
        break;
      case napi_float64_array:
      case napi_bigint64_array:
      case napi_biguint64_array:
        elemSize = 8;
        break;
      default:
        return false;
    }
    if (elemCount > static_cast<size_t>(INT32_MAX) / elemSize) {
      return false;
    }
    outLen = elemCount * elemSize;
    if (outLen > 0 && raw == nullptr) {
      return false;
    }
    outPtr = static_cast<const uint8_t*>(raw);
    return true;
  }
  return false;
}

void RequeueInputSlot(DecoderSession& session, const InputBufferSlot& slot) {
  std::lock_guard<std::mutex> qLock(session.queueMutex);
  if (!session.closing.load(std::memory_order_acquire) &&
      !session.flushing.load(std::memory_order_acquire)) {
    session.availableInputs.push_front(slot);
  }
}

void CleanupFailedSession(const std::shared_ptr<DecoderSession>& session) {
  if (!session) {
    return;
  }
  if (session->handle != 0) {
    std::lock_guard<std::mutex> lock(g_registryMutex);
    g_sessions.erase(session->handle);
  }
  session->closing.store(true, std::memory_order_release);
  if (session->codec) {
    OH_VideoDecoder_Stop(session->codec);
    {
      std::unique_lock<std::mutex> lock(session->queueMutex);
      session->callbackCv.wait_for(
        lock,
        std::chrono::milliseconds(kDestroyCallbackDrainMs),
        [&]() { return session->activeCallbacks.load(std::memory_order_acquire) == 0; });
    }
    OH_VideoDecoder_Destroy(session->codec);
    session->codec = nullptr;
  }
  if (session->window) {
    OH_NativeWindow_DestroyNativeWindow(session->window);
    session->window = nullptr;
  }
}

napi_value ProbeHardwareCodecs(napi_env env, napi_callback_info info) {
  (void)info;
  OH_AVCapability* hevcCap = OH_AVCodec_GetCapabilityByCategory(OH_AVCODEC_MIMETYPE_VIDEO_HEVC, false, HARDWARE);
  OH_AVCapability* avcCap = OH_AVCodec_GetCapabilityByCategory(OH_AVCODEC_MIMETYPE_VIDEO_AVC, false, HARDWARE);

  const bool hevcSupported = (hevcCap != nullptr) && OH_AVCapability_IsHardware(hevcCap);
  const bool avcSupported = (avcCap != nullptr) && OH_AVCapability_IsHardware(avcCap);
  const char* hevcName = hevcSupported ? OH_AVCapability_GetName(hevcCap) : "";
  const char* avcName = avcSupported ? OH_AVCapability_GetName(avcCap) : "";

  napi_value result = nullptr;
  if (napi_create_object(env, &result) != napi_ok) {
    return nullptr;
  }
  SetBoolProperty(env, result, "hevc", hevcSupported);
  SetBoolProperty(env, result, "avc", avcSupported);
  SetStringProperty(env, result, "hevcName", hevcName ? hevcName : "");
  SetStringProperty(env, result, "avcName", avcName ? avcName : "");
  return result;
}

napi_value CreateDecoder(napi_env env, napi_callback_info info) {
  size_t argc = 4;
  napi_value args[4] = {nullptr, nullptr, nullptr, nullptr};
  if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc != 4) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "createDecoder requires (codec, width, height, surfaceId)");
    return nullptr;
  }

  std::string codecStr;
  int32_t width = 0;
  int32_t height = 0;
  uint64_t surfaceId = 0;
  if (!ReadUtf8String(env, args[0], codecStr, 32) ||
      !ReadInt32(env, args[1], width) ||
      !ReadInt32(env, args[2], height) ||
      width < kMinVideoDim || width > kMaxVideoDim ||
      height < kMinVideoDim || height > kMaxVideoDim) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "invalid decoder codec or dimensions");
    return nullptr;
  }

  const char* mime = ResolveMimeType(codecStr);
  if (!mime) {
    napi_throw_error(env, "ERR_UNSUPPORTED_CODEC", "codec must be hevc or avc");
    return nullptr;
  }

  if (!ParseSurfaceId(env, args[3], surfaceId)) {
    napi_throw_error(env, "ERR_INVALID_SURFACE_ID", "invalid XComponent surfaceId");
    return nullptr;
  }

  OH_AVCapability* cap = OH_AVCodec_GetCapabilityByCategory(mime, false, HARDWARE);
  if (!cap || !OH_AVCapability_IsHardware(cap)) {
    napi_throw_error(env, "ERR_NO_HARDWARE_DECODER", "hardware video decoder unavailable");
    return nullptr;
  }
  const char* capName = OH_AVCapability_GetName(cap);

  OHNativeWindow* window = nullptr;
  if (OH_NativeWindow_CreateNativeWindowFromSurfaceId(surfaceId, &window) != 0 || !window) {
    napi_throw_error(env, "ERR_SURFACE_ATTACH_FAILED", "failed to create OHNativeWindow from surfaceId");
    return nullptr;
  }

  OH_AVCodec* codec = (capName && capName[0] != '\0')
    ? OH_VideoDecoder_CreateByName(capName)
    : OH_VideoDecoder_CreateByMime(mime);
  if (!codec) {
    OH_NativeWindow_DestroyNativeWindow(window);
    napi_throw_error(env, "ERR_DECODER_CREATE_FAILED", "failed to create OH_VideoDecoder");
    return nullptr;
  }

  auto session = std::make_shared<DecoderSession>();
  session->handle = g_nextHandle.fetch_add(1, std::memory_order_relaxed);
  session->codec = codec;
  session->window = window;
  session->mime = mime;
  session->codecName = capName ? capName : "";
  session->configuredWidth = width;
  session->configuredHeight = height;
  session->outputWidth.store(width, std::memory_order_relaxed);
  session->outputHeight.store(height, std::memory_order_relaxed);

  {
    std::lock_guard<std::mutex> lock(g_registryMutex);
    g_sessions.emplace(session->handle, session);
  }

  OH_AVCodecCallback callbacks{
    OnCodecError,
    OnStreamChanged,
    OnNeedInputBuffer,
    OnNewOutputBuffer
  };
  if (OH_VideoDecoder_RegisterCallback(codec, callbacks, reinterpret_cast<void*>(session->handle)) != AV_ERR_OK) {
    CleanupFailedSession(session);
    napi_throw_error(env, "ERR_DECODER_INIT_FAILED", "failed to register decoder callbacks");
    return nullptr;
  }

  if (OH_VideoDecoder_SetSurface(codec, window) != AV_ERR_OK) {
    CleanupFailedSession(session);
    napi_throw_error(env, "ERR_SURFACE_ATTACH_FAILED", "failed to bind decoder surface");
    return nullptr;
  }

  OH_AVFormat* format = OH_AVFormat_CreateVideoFormat(mime, width, height);
  if (!format) {
    CleanupFailedSession(session);
    napi_throw_error(env, "ERR_DECODER_INIT_FAILED", "failed to allocate decoder format");
    return nullptr;
  }
  if (OH_AVCapability_IsFeatureSupported(cap, VIDEO_LOW_LATENCY)) {
    OH_AVFormat_SetIntValue(format, OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY, 1);
  }
  const OH_AVErrCode cfgErr = OH_VideoDecoder_Configure(codec, format);
  OH_AVFormat_Destroy(format);
  if (cfgErr != AV_ERR_OK) {
    CleanupFailedSession(session);
    napi_throw_error(env, "ERR_DECODER_INIT_FAILED", "failed to configure decoder");
    return nullptr;
  }

  if (OH_VideoDecoder_Prepare(codec) != AV_ERR_OK ||
      OH_VideoDecoder_Start(codec) != AV_ERR_OK) {
    CleanupFailedSession(session);
    napi_throw_error(env, "ERR_DECODER_INIT_FAILED", "failed to prepare/start decoder");
    return nullptr;
  }

  napi_value outHandle = nullptr;
  napi_create_double(env, static_cast<double>(session->handle), &outHandle);
  return outHandle;
}

napi_value FeedAccessUnit(napi_env env, napi_callback_info info) {
  size_t argc = 4;
  napi_value args[4] = {nullptr, nullptr, nullptr, nullptr};
  if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc < 3 || argc > 4) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "feedAccessUnit requires (handle, data, ptsUs, [flags])");
    return nullptr;
  }

  uintptr_t handle = 0;
  int64_t ptsUs = 0;
  int32_t flags = 0;
  const uint8_t* payload = nullptr;
  size_t payloadLen = 0;
  bool payloadDetached = false;

  if (!ReadHandle(env, args[0], handle) ||
      !ExtractBinaryPayload(env, args[1], payload, payloadLen, payloadDetached) ||
      !ReadInt64(env, args[2], ptsUs) ||
      (argc == 4 && (!ReadInt32(env, args[3], flags) || flags < 0))) {
    if (payloadDetached) {
      napi_throw_type_error(env, "ERR_DETACHED_BUFFER", "feedAccessUnit payload ArrayBuffer is detached");
    } else {
      napi_throw_error(env, "ERR_INVALID_ARGS", "invalid feedAccessUnit arguments");
    }
    return nullptr;
  }

  const uint32_t nativeFlags = static_cast<uint32_t>(flags);
  const bool isEos = (nativeFlags & AVCODEC_BUFFER_FLAGS_EOS) != 0U;
  if (payloadLen == 0 && !isEos) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "feedAccessUnit requires non-empty payload unless EOS flag is set");
    return nullptr;
  }

  auto session = LookupSession(handle);
  bool accepted = false;
  if (session) {
    std::lock_guard<std::mutex> ctrlLock(session->controlMutex);
    if (!session->closing.load(std::memory_order_acquire) &&
        !session->flushing.load(std::memory_order_acquire) &&
        session->codec != nullptr) {
      InputBufferSlot slot{};
      bool hasSlot = false;
      {
        std::unique_lock<std::mutex> qLock(session->queueMutex);
        if (session->availableInputs.empty()) {
          session->inputCv.wait_for(
            qLock,
            std::chrono::milliseconds(kFeedWaitTimeoutMs),
            [&]() {
              return !session->availableInputs.empty() ||
                     session->closing.load(std::memory_order_acquire) ||
                     session->flushing.load(std::memory_order_acquire);
            });
        }
        if (!session->availableInputs.empty() &&
            !session->closing.load(std::memory_order_acquire) &&
            !session->flushing.load(std::memory_order_acquire)) {
          slot = session->availableInputs.front();
          session->availableInputs.pop_front();
          hasSlot = true;
        }
      }

      if (!hasSlot) {
        session->droppedFrames.fetch_add(1, std::memory_order_relaxed);
      } else {
        const int32_t capacity = OH_AVBuffer_GetCapacity(slot.buffer);
        uint8_t* dst = payloadLen > 0 ? OH_AVBuffer_GetAddr(slot.buffer) : nullptr;
        const bool canCopy = (payloadLen == 0) ||
          (dst != nullptr && payload != nullptr && capacity >= 0 && payloadLen <= static_cast<size_t>(capacity));
        if (!canCopy) {
          RequeueInputSlot(*session, slot);
          session->droppedFrames.fetch_add(1, std::memory_order_relaxed);
        } else {
          if (payloadLen > 0) {
            std::memcpy(dst, payload, payloadLen);
          }
          OH_AVCodecBufferAttr attr{};
          attr.pts = ptsUs;
          attr.size = static_cast<int32_t>(payloadLen);
          attr.offset = 0;
          attr.flags = nativeFlags;
          if (OH_AVBuffer_SetBufferAttr(slot.buffer, &attr) == AV_ERR_OK) {
            const OH_AVErrCode err = OH_VideoDecoder_PushInputBuffer(session->codec, slot.index);
            if (err == AV_ERR_OK) {
              session->framesSubmitted.fetch_add(1, std::memory_order_relaxed);
              session->bytesSubmitted.fetch_add(payloadLen, std::memory_order_relaxed);
              accepted = true;
            } else {
              session->lastError.store(static_cast<int32_t>(err), std::memory_order_release);
              session->decodeErrors.fetch_add(1, std::memory_order_relaxed);
            }
          } else {
            RequeueInputSlot(*session, slot);
            session->decodeErrors.fetch_add(1, std::memory_order_relaxed);
          }
        }
      }
    }
  }

  napi_value out = nullptr;
  napi_get_boolean(env, accepted, &out);
  return out;
}

napi_value FlushDecoder(napi_env env, napi_callback_info info) {
  size_t argc = 1;
  napi_value args[1] = {nullptr};
  if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc != 1) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "flushDecoder requires (handle)");
    return nullptr;
  }

  uintptr_t handle = 0;
  bool ok = false;
  if (ReadHandle(env, args[0], handle)) {
    auto session = LookupSession(handle);
    if (session) {
      std::lock_guard<std::mutex> ctrlLock(session->controlMutex);
      if (!session->closing.load(std::memory_order_acquire) && session->codec != nullptr) {
        session->flushing.store(true, std::memory_order_release);
        {
          std::lock_guard<std::mutex> qLock(session->queueMutex);
          session->availableInputs.clear();
        }
        session->inputCv.notify_all();

        OH_AVErrCode err = OH_VideoDecoder_Flush(session->codec);
        {
          std::lock_guard<std::mutex> qLock(session->queueMutex);
          session->availableInputs.clear();
        }
        session->flushing.store(false, std::memory_order_release);
        if (err == AV_ERR_OK) {
          err = OH_VideoDecoder_Start(session->codec);
        }
        if (err == AV_ERR_OK) {
          ok = true;
        } else {
          session->lastError.store(static_cast<int32_t>(err), std::memory_order_release);
          session->decodeErrors.fetch_add(1, std::memory_order_relaxed);
        }
      }
    }
  }

  napi_value out = nullptr;
  napi_get_boolean(env, ok, &out);
  return out;
}

napi_value DestroyDecoder(napi_env env, napi_callback_info info) {
  size_t argc = 1;
  napi_value args[1] = {nullptr};
  if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc != 1) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "destroyDecoder requires (handle)");
    return nullptr;
  }

  uintptr_t handle = 0;
  bool destroyed = false;
  if (ReadHandle(env, args[0], handle)) {
    std::shared_ptr<DecoderSession> session;
    {
      std::lock_guard<std::mutex> lock(g_registryMutex);
      auto it = g_sessions.find(handle);
      if (it != g_sessions.end()) {
        session = std::move(it->second);
        g_sessions.erase(it);
      }
    }
    if (session) {
      std::lock_guard<std::mutex> ctrlLock(session->controlMutex);
      session->closing.store(true, std::memory_order_release);
      {
        std::lock_guard<std::mutex> qLock(session->queueMutex);
        session->availableInputs.clear();
      }
      session->inputCv.notify_all();
      if (session->codec) {
        OH_VideoDecoder_Stop(session->codec);
        {
          std::unique_lock<std::mutex> qLock(session->queueMutex);
          session->callbackCv.wait_for(
            qLock,
            std::chrono::milliseconds(kDestroyCallbackDrainMs),
            [&]() { return session->activeCallbacks.load(std::memory_order_acquire) == 0; });
        }
        OH_VideoDecoder_Destroy(session->codec);
        session->codec = nullptr;
      }
      if (session->window) {
        OH_NativeWindow_DestroyNativeWindow(session->window);
        session->window = nullptr;
      }
      destroyed = true;
    }
  }

  napi_value out = nullptr;
  napi_get_boolean(env, destroyed, &out);
  return out;
}

napi_value GetDecoderStats(napi_env env, napi_callback_info info) {
  size_t argc = 1;
  napi_value args[1] = {nullptr};
  if (napi_get_cb_info(env, info, &argc, args, nullptr, nullptr) != napi_ok || argc != 1) {
    napi_throw_error(env, "ERR_INVALID_ARGS", "getDecoderStats requires (handle)");
    return nullptr;
  }

  uintptr_t handle = 0;
  std::shared_ptr<DecoderSession> session;
  if (ReadHandle(env, args[0], handle)) {
    session = LookupSession(handle);
  }

  napi_value result = nullptr;
  if (napi_create_object(env, &result) != napi_ok) {
    return nullptr;
  }

  if (!session) {
    SetBoolProperty(env, result, "active", false);
    SetStringProperty(env, result, "codecName", "");
    SetStringProperty(env, result, "mime", "");
    SetNumberProperty(env, result, "width", 0);
    SetNumberProperty(env, result, "height", 0);
    SetNumberProperty(env, result, "queuedInputBuffers", 0);
    SetNumberProperty(env, result, "framesSubmitted", 0);
    SetNumberProperty(env, result, "framesRendered", 0);
    SetNumberProperty(env, result, "bytesSubmitted", 0);
    SetNumberProperty(env, result, "droppedFrames", 0);
    SetNumberProperty(env, result, "decodeErrors", 0);
    SetNumberProperty(env, result, "eosCount", 0);
    SetNumberProperty(env, result, "streamChanges", 0);
    SetNumberProperty(env, result, "lastError", 0);
    return result;
  }

  size_t queuedInputs = 0;
  {
    std::lock_guard<std::mutex> qLock(session->queueMutex);
    queuedInputs = session->availableInputs.size();
  }

  SetBoolProperty(env, result, "active", !session->closing.load(std::memory_order_acquire));
  SetStringProperty(env, result, "codecName", session->codecName.c_str());
  SetStringProperty(env, result, "mime", session->mime.c_str());
  SetNumberProperty(env, result, "width", static_cast<double>(session->outputWidth.load(std::memory_order_acquire)));
  SetNumberProperty(env, result, "height", static_cast<double>(session->outputHeight.load(std::memory_order_acquire)));
  SetNumberProperty(env, result, "queuedInputBuffers", static_cast<double>(queuedInputs));
  SetNumberProperty(env, result, "framesSubmitted", static_cast<double>(session->framesSubmitted.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "framesRendered", static_cast<double>(session->framesRendered.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "bytesSubmitted", static_cast<double>(session->bytesSubmitted.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "droppedFrames", static_cast<double>(session->droppedFrames.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "decodeErrors", static_cast<double>(session->decodeErrors.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "eosCount", static_cast<double>(session->eosCount.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "streamChanges", static_cast<double>(session->streamChanges.load(std::memory_order_relaxed)));
  SetNumberProperty(env, result, "lastError", static_cast<double>(session->lastError.load(std::memory_order_acquire)));
  return result;
}

napi_value InitScreenVideo(napi_env env, napi_value exports) {
  napi_property_descriptor properties[] = {
    { "probeHardwareCodecs", nullptr, ProbeHardwareCodecs, nullptr, nullptr, nullptr, napi_default, nullptr },
    { "createDecoder", nullptr, CreateDecoder, nullptr, nullptr, nullptr, napi_default, nullptr },
    { "feedAccessUnit", nullptr, FeedAccessUnit, nullptr, nullptr, nullptr, napi_default, nullptr },
    { "flushDecoder", nullptr, FlushDecoder, nullptr, nullptr, nullptr, napi_default, nullptr },
    { "destroyDecoder", nullptr, DestroyDecoder, nullptr, nullptr, nullptr, napi_default, nullptr },
    { "getDecoderStats", nullptr, GetDecoderStats, nullptr, nullptr, nullptr, napi_default, nullptr },
  };
  if (napi_define_properties(env, exports, sizeof(properties) / sizeof(properties[0]), properties) != napi_ok) {
    return nullptr;
  }
  if (!RegisterWsFastMask(env, exports)) {
    return nullptr;
  }
  return exports;
}

}  // namespace
}  // namespace persona::screen_video

static napi_module g_personaScreenVideoModule = {
  1,
  0,
  nullptr,
  persona::screen_video::InitScreenVideo,
  "persona_screen_video",
  nullptr,
  { 0 }
};

extern "C" __attribute__((constructor)) void RegisterPersonaScreenVideo() {
  napi_module_register(&g_personaScreenVideoModule);
}
