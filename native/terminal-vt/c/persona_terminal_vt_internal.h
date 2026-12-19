#ifndef PERSONA_TERMINAL_VT_INTERNAL_H
#define PERSONA_TERMINAL_VT_INTERNAL_H

#include <stdbool.h>

#include "persona_terminal_vt.h"

/*
 * Feed and snapshot as one operation. With no data this only snapshots.
 * The callback borrows the buffer for the duration of the call, must not
 * reenter the bridge, and returns true when it has copied the whole buffer.
 * An acknowledgement only consumes changes after successful delivery.
 */
__attribute__((visibility("hidden")))
int persona_terminal_vt_feed_snapshot_to(
    persona_terminal_vt_handle handle, const uint8_t *data, size_t len, int ack_clean,
    bool (*deliver)(void *context, const uint8_t *snapshot, size_t snapshot_len), void *context);

#endif
