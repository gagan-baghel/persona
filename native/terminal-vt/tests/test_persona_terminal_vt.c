#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "persona_terminal_vt.h"
#include "persona_terminal_vt_internal.h"

enum { HEADER_SIZE = 40, ROW_SIZE = 12, CELL_SIZE = 28, LINK_SIZE = 8 };
enum { NONE = 0, PARTIAL = 1, FULL = 2 };

struct snapshot {
    uint8_t *bytes;
    size_t length;
    const uint8_t *rows, *cells, *links, *pool;
    uint32_t row_count, cell_count, link_count, pool_length;
    uint16_t cols, height;
};

static uint16_t u16(const uint8_t *in) {
    return (uint16_t)(in[0] | ((uint16_t)in[1] << 8));
}

static uint32_t u32(const uint8_t *in) {
    return in[0] | ((uint32_t)in[1] << 8) | ((uint32_t)in[2] << 16) | ((uint32_t)in[3] << 24);
}

static const uint8_t *row_at(const struct snapshot *s, uint32_t index) {
    return s->rows + index * ROW_SIZE;
}

static const uint8_t *cell_at(const struct snapshot *s, uint32_t index) {
    return s->cells + index * CELL_SIZE;
}

static struct snapshot read_snapshot(persona_terminal_vt_handle handle, int ack_clean) {
    struct snapshot s;
    assert(persona_terminal_vt_snapshot(handle, ack_clean, &s.bytes, &s.length) == 0);
    assert(s.length >= HEADER_SIZE && memcmp(s.bytes, "PTVT", 4) == 0 && u16(s.bytes + 4) == 1);
    assert(s.bytes[6] <= FULL && s.bytes[7] <= 1 && s.bytes[16] <= 1 && s.bytes[17] <= 3);
    assert(u16(s.bytes + 18) == 0 && u32(s.bytes + 36) == 0);
    s.cols = u16(s.bytes + 8);
    s.height = u16(s.bytes + 10);
    s.row_count = u32(s.bytes + 20);
    s.cell_count = u32(s.bytes + 24);
    s.link_count = u32(s.bytes + 28);
    s.pool_length = u32(s.bytes + 32);
    assert(s.cols > 0 && s.height > 0 && s.row_count <= s.height);
    assert(u16(s.bytes + 12) < s.cols && u16(s.bytes + 14) < s.height);
    assert(s.cell_count == (uint32_t)s.cols * s.row_count);
    assert((s.bytes[6] != NONE || s.row_count == 0) && (s.bytes[6] != FULL || s.row_count == s.height));
    assert(s.length == HEADER_SIZE + (size_t)s.row_count * ROW_SIZE + (size_t)s.cell_count * CELL_SIZE +
                           (size_t)s.link_count * LINK_SIZE + s.pool_length);
    s.rows = s.bytes + HEADER_SIZE;
    s.cells = s.rows + s.row_count * ROW_SIZE;
    s.links = s.cells + (size_t)s.cell_count * CELL_SIZE;
    s.pool = s.links + s.link_count * LINK_SIZE;
    for (uint32_t i = 0; i < s.row_count; ++i) {
        const uint8_t *row = row_at(&s, i);
        assert(u32(row) < s.height && (i == 0 || u32(row) > u32(row_at(&s, i - 1))));
        assert(u32(row + 4) == i * s.cols && u32(row + 8) == s.cols);
    }
    for (uint32_t i = 0; i < s.cell_count; ++i) {
        const uint8_t *cell = cell_at(&s, i);
        assert(u16(cell) == i % s.cols && cell[2] <= 2);
        assert(cell[3] <= 2 && cell[4] <= 2 && cell[5] == 0 && u16(cell + 6) < 0x600);
        assert(u32(cell + 16) <= s.link_count);
        assert(u32(cell + 20) <= s.pool_length && u32(cell + 24) <= s.pool_length - u32(cell + 20));
        assert(cell[2] != 0 || u32(cell + 24) == 0);
    }
    for (uint32_t i = 0; i < s.link_count; ++i) {
        const uint8_t *link = s.links + i * LINK_SIZE;
        assert(u32(link) < s.pool_length && u32(link + 4) > 0 && u32(link + 4) <= s.pool_length - u32(link));
    }
    return s;
}

static void dispose(struct snapshot s) {
    persona_terminal_vt_buffer_free(s.bytes);
}

static void type(persona_terminal_vt_handle handle, const char *text) {
    assert(persona_terminal_vt_feed(handle, (const uint8_t *)text, strlen(text)) == 0);
}

static void check_cell(const struct snapshot *s, uint32_t index, uint8_t width, const char *grapheme) {
    assert(index < s->cell_count);
    const uint8_t *cell = cell_at(s, index);
    size_t length = strlen(grapheme);
    assert(cell[2] == width && u32(cell + 24) == length);
    assert(memcmp(s->pool + u32(cell + 20), grapheme, length) == 0);
}

static void lifecycle(void) {
    assert(persona_terminal_vt_abi_version() == 1);
    assert(strcmp(persona_terminal_vt_upstream_version(), "1.0.2") == 0);
    assert(persona_terminal_vt_create(0, 20, 0) == 0);
    assert(persona_terminal_vt_create(20, 0, 0) == 0);
    persona_terminal_vt_handle handle = persona_terminal_vt_create(20, 10, 0);
    assert(handle != 0);
    assert(persona_terminal_vt_feed(handle, NULL, 0) == 0);
    assert(persona_terminal_vt_feed(handle, NULL, 1) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_feed(0, NULL, 0) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_resize(handle, 20, 0) == PERSONA_TERMINAL_VT_INVALID);
    uint8_t *buffer = NULL;
    size_t length = 0;
    assert(persona_terminal_vt_snapshot(handle, 1, NULL, &length) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_snapshot(handle, 1, &buffer, NULL) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_snapshot(0, 1, &buffer, &length) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_destroy(0) == PERSONA_TERMINAL_VT_INVALID);
    persona_terminal_vt_buffer_free(NULL);

    struct snapshot s = read_snapshot(handle, 1);
    assert(s.bytes[6] == FULL && s.cols == 20 && s.height == 10);
    dispose(s);
    assert(persona_terminal_vt_resize(handle, 25, 12) == 0);
    s = read_snapshot(handle, 1);
    assert(s.bytes[6] == FULL && s.cols == 25 && s.height == 12);
    dispose(s);
    type(handle, "old\xe4");
    assert(persona_terminal_vt_reset(handle) == 0);
    type(handle, "N");
    s = read_snapshot(handle, 1);
    assert(s.bytes[6] == FULL && s.cols == 25 && s.height == 12);
    check_cell(&s, 0, 1, "N");
    check_cell(&s, 1, 1, "");
    dispose(s);

    assert(persona_terminal_vt_destroy(handle) == 0);
    persona_terminal_vt_handle next = persona_terminal_vt_create(20, 10, 100);
    assert(next != 0 && next != handle);
    assert(persona_terminal_vt_destroy(handle) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_reset(handle) == PERSONA_TERMINAL_VT_INVALID);
    assert(persona_terminal_vt_destroy(next) == 0);
    puts("C lifecycle, argument validation, stale handles, resize, and reset: PASS");
}

static void graphemes_and_links(void) {
    persona_terminal_vt_handle handle = persona_terminal_vt_create(20, 4, 100);
    assert(handle != 0);
    type(handle, "\xe4");
    struct snapshot s = read_snapshot(handle, 1);
    check_cell(&s, 0, 1, "");
    dispose(s);
    type(handle, "\xb8\xad" "e\xcc");
    type(handle, "\x81\033[1;3;4;38;5;208;48;2;32;64;96m"
                 "\033]8;;https://example.com/vt\033\\XY\033]8;;\033\\"
                 "\033]8;;https://example.com/vt\033\\Z\033]8;;\033\\");
    s = read_snapshot(handle, 1);
    check_cell(&s, 0, 2, "\xe4\xb8\xad");
    check_cell(&s, 1, 0, "");
    check_cell(&s, 2, 1, "e\xcc\x81");
    check_cell(&s, 3, 1, "X");
    check_cell(&s, 5, 1, "Z");
    assert(s.link_count == 1 && u32(s.links + 4) == strlen("https://example.com/vt"));
    assert(memcmp(s.pool + u32(s.links), "https://example.com/vt", u32(s.links + 4)) == 0);
    for (uint32_t i = 3; i <= 5; ++i) {
        const uint8_t *cell = cell_at(&s, i);
        assert(cell[3] == 1 && u32(cell + 8) == 208 && cell[4] == 2 && u32(cell + 12) == 0x204060);
        assert(u16(cell + 6) == 0x103 && u32(cell + 16) == 1);
    }
    dispose(s);

    type(handle, "\033[?1049h\033[H\033[0mV\033[5 q\033[?25l");
    s = read_snapshot(handle, 1);
    assert(s.bytes[6] == FULL && s.bytes[7] == 1 && s.bytes[16] == 0 && s.bytes[17] == 0);
    check_cell(&s, 0, 1, "V");
    dispose(s);
    type(handle, "\033[?1049l\033[?25h");
    s = read_snapshot(handle, 1);
    assert(s.bytes[6] == FULL && s.bytes[7] == 0 && s.bytes[16] == 1);
    assert(u16(s.bytes + 12) == 6 && u16(s.bytes + 14) == 0);
    check_cell(&s, 0, 2, "\xe4\xb8\xad");
    dispose(s);
    assert(persona_terminal_vt_destroy(handle) == 0);
    puts("C split UTF-8, graphemes, colors, OSC 8 deduplication, and alternate screen: PASS");
}

static bool reject_snapshot(void *called, const uint8_t *bytes, size_t length) {
    assert(length >= HEADER_SIZE && bytes[6] == PARTIAL && u32(bytes + 20) == 3);
    *(bool *)called = true;
    return false;
}

static void dirty_rows(void) {
    persona_terminal_vt_handle handle = persona_terminal_vt_create(120, 80, 0);
    assert(handle != 0);
    dispose(read_snapshot(handle, 1));
    type(handle, "A\033[66;1HB\033[80;1HC");
    struct snapshot first = read_snapshot(handle, 0);
    assert(first.bytes[6] == PARTIAL && first.row_count == 3);
    assert(u32(row_at(&first, 0)) == 0 && u32(row_at(&first, 1)) == 65 && u32(row_at(&first, 2)) == 79);
    check_cell(&first, 0, 1, "A");
    check_cell(&first, 120, 1, "B");
    check_cell(&first, 240, 1, "C");
    bool called = false;
    assert(persona_terminal_vt_feed_snapshot_to(handle, NULL, 0, 1, reject_snapshot, &called) != 0 && called);
    struct snapshot acknowledge = read_snapshot(handle, 1);
    assert(acknowledge.length == first.length && memcmp(acknowledge.bytes, first.bytes, first.length) == 0);
    dispose(first);
    dispose(acknowledge);
    struct snapshot clean = read_snapshot(handle, 1);
    assert(clean.bytes[6] == NONE && clean.row_count == 0 && clean.length == HEADER_SIZE);
    dispose(clean);
    type(handle, "\033[2;1HD");
    dispose(read_snapshot(handle, 0));
    type(handle, "\033[3;1HE");
    struct snapshot accumulated = read_snapshot(handle, 1);
    assert(accumulated.row_count == 3 && u32(row_at(&accumulated, 0)) == 1 &&
           u32(row_at(&accumulated, 1)) == 2 && u32(row_at(&accumulated, 2)) == 79);
    dispose(accumulated);
    assert(persona_terminal_vt_destroy(handle) == 0);
    puts("C 120x80 partial rows {0,65,79}, ACK, and rejected delivery: PASS");
}

struct recorded_step {
    const char *data;
    size_t length;
    uint16_t reset_cols, reset_rows, cols, rows, cursor_col, cursor_row;
    int visible;
    const char *const *text;
};

struct recorded_case {
    uint16_t cols, rows;
    const struct recorded_step *steps;
    size_t count;
};

#include "recorded-fixture.inc"

static void compare_recorded_row(const struct snapshot *s, const uint8_t *row, const char *expected) {
    static const uint8_t wide_continuation[] = {0xef, 0xbf, 0xb0};
    uint32_t index = u32(row + 4);
    size_t remaining = strlen(expected);
    for (uint32_t col = 0; col < s->cols; ++col) {
        const uint8_t *cell = cell_at(s, index + col);
        size_t length = u32(cell + 24);
        const uint8_t *text = s->pool + u32(cell + 20);
        if (cell[2] == 0) {
            text = wide_continuation;
            length = sizeof(wide_continuation);
        } else if (length == 0) {
            text = (const uint8_t *)" ";
            length = 1;
        }
        if (length > remaining || memcmp(text, expected, length) != 0) {
            fprintf(stderr, "recorded fixture differs at row %u col %u (snapshot 0x%02x, expected 0x%02x)\n",
                    u32(row), col, text[0], (uint8_t)*expected);
            abort();
        }
        expected += length;
        remaining -= length;
    }
    assert(remaining == 0);
}

static void recorded(void) {
    for (size_t i = 0; i < sizeof(recorded_cases) / sizeof(recorded_cases[0]); ++i) {
        const struct recorded_case *test = &recorded_cases[i];
        persona_terminal_vt_handle handle = persona_terminal_vt_create(test->cols, test->rows, 1000);
        assert(handle != 0);
        const struct recorded_step *previous = NULL;
        for (size_t j = 0; j < test->count; ++j) {
            const struct recorded_step *step = &test->steps[j];
            if (step->reset_cols != 0) {
                assert(persona_terminal_vt_resize(handle, step->reset_cols, step->reset_rows) == 0);
                assert(persona_terminal_vt_reset(handle) == 0);
                previous = NULL;
            }
            assert(persona_terminal_vt_feed(handle, (const uint8_t *)step->data, step->length) == 0);
            struct snapshot s = read_snapshot(handle, 1);
            assert(s.cols == step->cols && s.height == step->rows);
            assert(u16(s.bytes + 12) == step->cursor_col && u16(s.bytes + 14) == step->cursor_row);
            assert(s.bytes[16] == step->visible);
            uint32_t entry = 0;
            for (uint32_t row = 0; row < s.height; ++row) {
                if (entry < s.row_count && u32(row_at(&s, entry)) == row) {
                    compare_recorded_row(&s, row_at(&s, entry++), step->text[row]);
                } else {
                    assert(previous != NULL && row < previous->rows &&
                           strcmp(previous->text[row], step->text[row]) == 0);
                }
            }
            assert(entry == s.row_count);
            previous = step;
            dispose(s);
        }
        assert(persona_terminal_vt_destroy(handle) == 0);
        printf("C shared recorded.json case %zu (%zu frames): PASS\n", i + 1, test->count);
    }
}

int main(void) {
    lifecycle();
    graphemes_and_links();
    dirty_rows();
    recorded();
    return 0;
}
