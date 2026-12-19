#ifndef PERSONA_TERMINAL_VT_H
#define PERSONA_TERMINAL_VT_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef uint64_t persona_terminal_vt_handle;

enum persona_terminal_vt_result {
    PERSONA_TERMINAL_VT_OK = 0,
    PERSONA_TERMINAL_VT_INVALID = -1,
    PERSONA_TERMINAL_VT_ERROR = -2
};

uint32_t persona_terminal_vt_abi_version(void);
const char *persona_terminal_vt_upstream_version(void);

/**
 * Create a terminal, returning zero on failure. Dimensions must be positive.
 * Scrollback is measured in physical lines, with libghostty pruning at page
 * boundaries. Use zero to disable scrollback and SIZE_MAX for unlimited history.
 * Serialize stream writes in the order they were received.
 */
persona_terminal_vt_handle persona_terminal_vt_create(
    uint16_t cols, uint16_t rows, size_t max_scrollback);

/** Invalidate a handle. Operations already using it can complete. */
int persona_terminal_vt_destroy(persona_terminal_vt_handle handle);
int persona_terminal_vt_feed(
    persona_terminal_vt_handle handle, const uint8_t *data, size_t len);
int persona_terminal_vt_resize(
    persona_terminal_vt_handle handle, uint16_t cols, uint16_t rows);
int persona_terminal_vt_reset(persona_terminal_vt_handle handle);

/**
 * Serialize a PTVT snapshot. The caller owns the returned buffer and frees it
 * with persona_terminal_vt_buffer_free. On failure, the outputs are cleared and
 * unread changes remain available. A successful snapshot with nonzero
 * ack_clean consumes the reported changes.
 */
int persona_terminal_vt_snapshot(
    persona_terminal_vt_handle handle, int ack_clean, uint8_t **out_buf, size_t *out_len);
void persona_terminal_vt_buffer_free(void *buffer);

#ifdef __cplusplus
}
#endif

#endif
