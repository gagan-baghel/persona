#include <jni.h>
#include <limits.h>
#include <stdint.h>
#include <stdlib.h>

#include "persona_terminal_vt.h"
#include "persona_terminal_vt_internal.h"

static void throw_java(JNIEnv *env, const char *name, const char *message) {
    if ((*env)->ExceptionCheck(env)) {
        return;
    }
    jclass type = (*env)->FindClass(env, name);
    if (type != NULL) {
        (*env)->ThrowNew(env, type, message);
        (*env)->DeleteLocalRef(env, type);
    }
}

static void check_status(JNIEnv *env, int status) {
    if (status != PERSONA_TERMINAL_VT_OK) {
        throw_java(env, "java/lang/IllegalStateException", "Terminal operation failed");
    }
}

static int valid_size(JNIEnv *env, jint cols, jint rows) {
    if (cols > 0 && cols <= UINT16_MAX && rows > 0 && rows <= UINT16_MAX) {
        return 1;
    }
    throw_java(env, "java/lang/IllegalArgumentException", "Terminal dimensions are out of range");
    return 0;
}

static int copy_slice(JNIEnv *env, jbyteArray bytes, jint offset, jint length, uint8_t **result) {
    *result = NULL;
    if (bytes == NULL) {
        throw_java(env, "java/lang/NullPointerException", "Terminal input is null");
        return 0;
    }
    jsize size = (*env)->GetArrayLength(env, bytes);
    if (offset < 0 || length < 0 || offset > size || length > size - offset) {
        throw_java(env, "java/lang/IndexOutOfBoundsException", "Terminal input slice is out of bounds");
        return 0;
    }
    if (length == 0) {
        return 1;
    }

    uint8_t *copy = malloc((size_t)length);
    if (copy == NULL) {
        throw_java(env, "java/lang/OutOfMemoryError", "Could not copy terminal input");
        return 0;
    }
    (*env)->GetByteArrayRegion(env, bytes, offset, length, (jbyte *)copy);
    if ((*env)->ExceptionCheck(env)) {
        free(copy);
        return 0;
    }
    *result = copy;
    return 1;
}

struct snapshot_delivery {
    JNIEnv *env;
    jbyteArray array;
};

static bool deliver_snapshot(void *context, const uint8_t *buffer, size_t length) {
    struct snapshot_delivery *delivery = context;
    JNIEnv *env = delivery->env;
    if (length > INT32_MAX) {
        throw_java(env, "java/lang/IllegalStateException", "Terminal snapshot exceeds the Java array limit");
        return false;
    }
    jbyteArray array = (*env)->NewByteArray(env, (jsize)length);
    if (array == NULL) {
        return false;
    }
    (*env)->SetByteArrayRegion(env, array, 0, (jsize)length, (const jbyte *)buffer);
    if ((*env)->ExceptionCheck(env)) {
        (*env)->DeleteLocalRef(env, array);
        return false;
    }
    delivery->array = array;
    return true;
}

static jbyteArray snapshot(JNIEnv *env, jlong handle, const uint8_t *data, size_t length, jboolean ack_clean) {
    struct snapshot_delivery delivery = {env, NULL};
    int status = persona_terminal_vt_feed_snapshot_to((persona_terminal_vt_handle)handle, data, length,
                                                     ack_clean != JNI_FALSE, deliver_snapshot, &delivery);
    if (status != PERSONA_TERMINAL_VT_OK) {
        if (delivery.array != NULL) {
            (*env)->DeleteLocalRef(env, delivery.array);
        }
        check_status(env, status);
        return NULL;
    }
    return delivery.array;
}

JNIEXPORT jint JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeAbiVersion(JNIEnv *env, jclass cls) {
    (void)env;
    (void)cls;
    return (jint)persona_terminal_vt_abi_version();
}

JNIEXPORT jlong JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeCreate(JNIEnv *env, jclass cls, jint cols, jint rows,
                                                          jint max_scrollback) {
    (void)cls;
    if (!valid_size(env, cols, rows)) {
        return 0;
    }
    if (max_scrollback < 0) {
        throw_java(env, "java/lang/IllegalArgumentException", "Terminal scrollback is negative");
        return 0;
    }
    persona_terminal_vt_handle handle =
        persona_terminal_vt_create((uint16_t)cols, (uint16_t)rows, (size_t)max_scrollback);
    if (handle == 0) {
        throw_java(env, "java/lang/IllegalStateException", "Could not create terminal");
    }
    return (jlong)handle;
}

JNIEXPORT void JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeDestroy(JNIEnv *env, jclass cls, jlong handle) {
    (void)cls;
    check_status(env, persona_terminal_vt_destroy((persona_terminal_vt_handle)handle));
}

JNIEXPORT void JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeFeed(JNIEnv *env, jclass cls, jlong handle, jbyteArray bytes,
                                                        jint offset, jint length) {
    (void)cls;
    uint8_t *data;
    if (copy_slice(env, bytes, offset, length, &data)) {
        int status = persona_terminal_vt_feed((persona_terminal_vt_handle)handle, data, (size_t)length);
        free(data);
        check_status(env, status);
    }
}

JNIEXPORT void JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeResize(JNIEnv *env, jclass cls, jlong handle, jint cols,
                                                          jint rows) {
    (void)cls;
    if (valid_size(env, cols, rows)) {
        check_status(env, persona_terminal_vt_resize((persona_terminal_vt_handle)handle, (uint16_t)cols,
                                                     (uint16_t)rows));
    }
}

JNIEXPORT void JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeReset(JNIEnv *env, jclass cls, jlong handle) {
    (void)cls;
    check_status(env, persona_terminal_vt_reset((persona_terminal_vt_handle)handle));
}

JNIEXPORT jbyteArray JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeSnapshot(JNIEnv *env, jclass cls, jlong handle,
                                                            jboolean ack_clean) {
    (void)cls;
    return snapshot(env, handle, NULL, 0, ack_clean);
}

JNIEXPORT jbyteArray JNICALL
Java_persona_core_terminalvt_NativeTerminalVt_nativeFeedAndSnapshot(JNIEnv *env, jclass cls, jlong handle,
                                                                   jbyteArray bytes, jint offset, jint length,
                                                                   jboolean ack_clean) {
    (void)cls;
    uint8_t *data;
    if (!copy_slice(env, bytes, offset, length, &data)) {
        return NULL;
    }
    jbyteArray array = snapshot(env, handle, data, (size_t)length, ack_clean);
    free(data);
    return array;
}
