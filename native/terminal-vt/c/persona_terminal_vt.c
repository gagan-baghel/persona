#include "persona_terminal_vt_internal.h"

#include <ghostty/vt.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

typedef struct Terminal {
    struct Terminal *next;
    persona_terminal_vt_handle handle;
    size_t references;
    pthread_mutex_t lock;
    GhosttyTerminal terminal;
    GhosttyRenderState render;
    GhosttyRenderStateRowIterator row_iterator;
    GhosttyRenderStateRowCells cells;
    size_t max_scrollback;
} Terminal;

/* The registry owns one reference. Acquired references outlive removal from it. */
static pthread_mutex_t registry_lock = PTHREAD_MUTEX_INITIALIZER;
static Terminal *registry;
static persona_terminal_vt_handle next_handle = 1;

static GhosttyTerminal new_terminal(uint16_t cols, uint16_t rows, size_t max_scrollback)
{
    GhosttyTerminal terminal = NULL;
    if (ghostty_terminal_new(NULL, &terminal, cols, rows) != GHOSTTY_SUCCESS)
        return NULL;

    size_t max_bytes = max_scrollback == 0 ? 0 : SIZE_MAX;
    if (ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SCROLLBACK_MAX_BYTES,
                             &max_bytes) != GHOSTTY_SUCCESS ||
        ghostty_terminal_set(terminal, GHOSTTY_TERMINAL_OPT_SCROLLBACK_MAX_LINES,
                             &max_scrollback) != GHOSTTY_SUCCESS) {
        ghostty_terminal_free(terminal);
        return NULL;
    }
    return terminal;
}

static void free_terminal(Terminal *terminal)
{
    ghostty_render_state_row_cells_free(terminal->cells);
    ghostty_render_state_row_iterator_free(terminal->row_iterator);
    ghostty_render_state_free(terminal->render);
    ghostty_terminal_free(terminal->terminal);
    pthread_mutex_destroy(&terminal->lock);
    free(terminal);
}

static Terminal *acquire_terminal(persona_terminal_vt_handle handle)
{
    pthread_mutex_lock(&registry_lock);
    Terminal *terminal = registry;
    while (terminal && terminal->handle != handle)
        terminal = terminal->next;
    if (terminal) ++terminal->references;
    pthread_mutex_unlock(&registry_lock);

    if (terminal) pthread_mutex_lock(&terminal->lock);
    return terminal;
}

static void release_reference(Terminal *terminal)
{
    pthread_mutex_lock(&registry_lock);
    bool unused = --terminal->references == 0;
    pthread_mutex_unlock(&registry_lock);
    if (unused) free_terminal(terminal);
}

static void release_terminal(Terminal *terminal)
{
    pthread_mutex_unlock(&terminal->lock);
    release_reference(terminal);
}

uint32_t persona_terminal_vt_abi_version(void)
{
    return 1;
}

const char *persona_terminal_vt_upstream_version(void)
{
    return ghostty_version();
}

persona_terminal_vt_handle persona_terminal_vt_create(
    uint16_t cols, uint16_t rows, size_t max_scrollback)
{
    if (cols == 0 || rows == 0) return 0;
    Terminal *terminal = calloc(1, sizeof(*terminal));
    if (!terminal) return 0;
    if (pthread_mutex_init(&terminal->lock, NULL) != 0) {
        free(terminal);
        return 0;
    }

    terminal->max_scrollback = max_scrollback;
    terminal->terminal = new_terminal(cols, rows, max_scrollback);
    if (!terminal->terminal ||
        ghostty_render_state_row_iterator_new(NULL, &terminal->row_iterator) != GHOSTTY_SUCCESS ||
        ghostty_render_state_row_cells_new(NULL, &terminal->cells) != GHOSTTY_SUCCESS) {
        free_terminal(terminal);
        return 0;
    }

    pthread_mutex_lock(&registry_lock);
    persona_terminal_vt_handle handle = next_handle;
    if (handle != 0) {
        ++next_handle;
        terminal->handle = handle;
        terminal->references = 1;
        terminal->next = registry;
        registry = terminal;
    }
    pthread_mutex_unlock(&registry_lock);

    if (handle == 0) free_terminal(terminal);
    return handle;
}

int persona_terminal_vt_destroy(persona_terminal_vt_handle handle)
{
    pthread_mutex_lock(&registry_lock);
    Terminal **entry = &registry;
    while (*entry && (*entry)->handle != handle)
        entry = &(*entry)->next;
    Terminal *terminal = *entry;
    if (terminal) *entry = terminal->next;
    pthread_mutex_unlock(&registry_lock);

    if (!terminal) return PERSONA_TERMINAL_VT_INVALID;
    release_reference(terminal);
    return PERSONA_TERMINAL_VT_OK;
}

int persona_terminal_vt_feed(
    persona_terminal_vt_handle handle, const uint8_t *data, size_t len)
{
    if (!data && len) return PERSONA_TERMINAL_VT_INVALID;
    Terminal *terminal = acquire_terminal(handle);
    if (!terminal) return PERSONA_TERMINAL_VT_INVALID;
    if (len) ghostty_terminal_vt_write(terminal->terminal, data, len);
    release_terminal(terminal);
    return PERSONA_TERMINAL_VT_OK;
}

int persona_terminal_vt_resize(
    persona_terminal_vt_handle handle, uint16_t cols, uint16_t rows)
{
    if (cols == 0 || rows == 0) return PERSONA_TERMINAL_VT_INVALID;
    Terminal *terminal = acquire_terminal(handle);
    if (!terminal) return PERSONA_TERMINAL_VT_INVALID;
    GhosttyResult result = ghostty_terminal_resize(terminal->terminal, cols, rows, 0, 0);
    release_terminal(terminal);
    return result == GHOSTTY_SUCCESS ? PERSONA_TERMINAL_VT_OK : PERSONA_TERMINAL_VT_ERROR;
}

int persona_terminal_vt_reset(persona_terminal_vt_handle handle)
{
    Terminal *terminal = acquire_terminal(handle);
    if (!terminal) return PERSONA_TERMINAL_VT_INVALID;

    /* A new terminal resets pending UTF-8 and escape bytes in the stream. */
    uint16_t cols, rows;
    GhosttyTerminal replacement = NULL;
    if (ghostty_terminal_get(terminal->terminal, GHOSTTY_TERMINAL_DATA_COLS, &cols) == GHOSTTY_SUCCESS &&
        ghostty_terminal_get(terminal->terminal, GHOSTTY_TERMINAL_DATA_ROWS, &rows) == GHOSTTY_SUCCESS)
        replacement = new_terminal(cols, rows, terminal->max_scrollback);
    if (replacement) {
        ghostty_render_state_free(terminal->render);
        terminal->render = NULL;
        ghostty_terminal_free(terminal->terminal);
        terminal->terminal = replacement;
    }
    release_terminal(terminal);
    return replacement ? PERSONA_TERMINAL_VT_OK : PERSONA_TERMINAL_VT_ERROR;
}

enum { HEADER_BYTES = 40, ROW_BYTES = 12, CELL_BYTES = 28, LINK_BYTES = 8 };

/* Preserve v1 values if a later libghostty release changes the C ABI. */
_Static_assert(GHOSTTY_RENDER_STATE_DIRTY_FALSE == 0 &&
               GHOSTTY_RENDER_STATE_DIRTY_PARTIAL == 1 &&
               GHOSTTY_RENDER_STATE_DIRTY_FULL == 2, "PTVT dirty state");
_Static_assert(GHOSTTY_CURSOR_STYLE_BAR == 0 && GHOSTTY_CURSOR_STYLE_BLOCK == 1 &&
               GHOSTTY_CURSOR_STYLE_UNDERLINE == 2 && GHOSTTY_CURSOR_STYLE_BLOCK_HOLLOW == 3,
               "PTVT cursor style");
_Static_assert(GHOSTTY_STYLE_COLOR_NONE == 0 && GHOSTTY_STYLE_COLOR_PALETTE == 1 &&
               GHOSTTY_STYLE_COLOR_RGB == 2, "PTVT color tags");
_Static_assert(GHOSTTY_STYLE_FLAG_BOLD == (1u << 0) && GHOSTTY_STYLE_FLAG_ITALIC == (1u << 1) &&
               GHOSTTY_STYLE_FLAG_FAINT == (1u << 2) && GHOSTTY_STYLE_FLAG_BLINK == (1u << 3) &&
               GHOSTTY_STYLE_FLAG_INVERSE == (1u << 4) && GHOSTTY_STYLE_FLAG_INVISIBLE == (1u << 5) &&
               GHOSTTY_STYLE_FLAG_STRIKETHROUGH == (1u << 6) && GHOSTTY_STYLE_FLAG_OVERLINE == (1u << 7) &&
               GHOSTTY_STYLE_UNDERLINE_SHIFT == 8, "PTVT style flags");
_Static_assert(GHOSTTY_SGR_UNDERLINE_NONE == 0 && GHOSTTY_SGR_UNDERLINE_SINGLE == 1 &&
               GHOSTTY_SGR_UNDERLINE_DOUBLE == 2 && GHOSTTY_SGR_UNDERLINE_CURLY == 3 &&
               GHOSTTY_SGR_UNDERLINE_DOTTED == 4 && GHOSTTY_SGR_UNDERLINE_DASHED == 5,
               "PTVT underline styles");

typedef struct {
    uint8_t *data;
    size_t len;
    size_t capacity;
} Buffer;

typedef struct {
    uint32_t offset;
    uint32_t len;
    uint64_t hash;
} Link;

typedef struct {
    Link *links;
    uint32_t *slots;
    size_t count;
    size_t capacity;
} LinkTable;

static void put_u16(uint8_t *dst, uint16_t value)
{
    dst[0] = (uint8_t)value;
    dst[1] = (uint8_t)(value >> 8);
}

static void put_u32(uint8_t *dst, uint32_t value)
{
    dst[0] = (uint8_t)value;
    dst[1] = (uint8_t)(value >> 8);
    dst[2] = (uint8_t)(value >> 16);
    dst[3] = (uint8_t)(value >> 24);
}

static bool reserve(Buffer *buffer, size_t extra)
{
    if (extra > UINT32_MAX - buffer->len) return false;
    size_t required = buffer->len + extra;
    if (required <= buffer->capacity) return true;
    size_t capacity = buffer->capacity <= UINT32_MAX / 2
        ? buffer->capacity * 2 : UINT32_MAX;
    if (capacity < required) capacity = required;
    uint8_t *data = realloc(buffer->data, capacity);
    if (!data) return false;
    buffer->data = data;
    buffer->capacity = capacity;
    return true;
}

static bool is_utf8(const uint8_t *data, size_t len)
{
    size_t i = 0;
    while (i < len) {
        uint8_t lead = data[i++];
        if (lead <= 0x7f) continue;
        if (lead < 0xc2 || lead > 0xf4) return false;

        size_t following = lead <= 0xdf ? 1 : lead <= 0xef ? 2 : 3;
        if (len - i < following) return false;
        /* Reject overlong forms, surrogates, and values beyond U+10FFFF. */
        uint8_t next = data[i];
        if ((lead == 0xe0 && next < 0xa0) || (lead == 0xed && next >= 0xa0) ||
            (lead == 0xf0 && next < 0x90) || (lead == 0xf4 && next >= 0x90))
            return false;
        for (size_t j = 0; j < following; ++j)
            if ((data[i++] & 0xc0) != 0x80) return false;
    }
    return true;
}

static uint64_t hash_bytes(const uint8_t *bytes, size_t len)
{
    uint64_t hash = UINT64_C(14695981039346656037);
    for (size_t i = 0; i < len; ++i)
        hash = (hash ^ bytes[i]) * UINT64_C(1099511628211);
    return hash;
}

static bool grow_links(LinkTable *table)
{
    if (table->capacity > SIZE_MAX / (2 * sizeof(Link))) return false;
    size_t capacity = table->capacity ? table->capacity * 2 : 16;
    uint32_t *slots = calloc(capacity, sizeof(*slots));
    if (!slots) return false;
    Link *links = realloc(table->links, capacity / 2 * sizeof(*links));
    if (!links) {
        free(slots);
        return false;
    }
    for (size_t i = 0; i < table->count; ++i) {
        size_t slot = links[i].hash & (capacity - 1);
        while (slots[slot]) slot = (slot + 1) & (capacity - 1);
        slots[slot] = (uint32_t)(i + 1);
    }
    free(table->slots);
    table->slots = slots;
    table->links = links;
    table->capacity = capacity;
    return true;
}

/* The URI is staged after the end of the pool and committed only if unique. */
static bool intern_link(Buffer *buffer, size_t pool_start, size_t len,
                        LinkTable *table, uint32_t *index)
{
    const uint8_t *uri = buffer->data + buffer->len;
    if (!len || !is_utf8(uri, len)) {
        *index = 0;
        return true;
    }

    if (table->count == table->capacity / 2 && !grow_links(table)) return false;
    uint64_t hash = hash_bytes(uri, len);
    size_t slot = hash & (table->capacity - 1);
    while (table->slots[slot]) {
        uint32_t id = table->slots[slot];
        const Link *existing = &table->links[id - 1];
        if (existing->hash == hash && existing->len == len &&
            memcmp(buffer->data + pool_start + existing->offset, uri, len) == 0) {
            *index = id;
            return true;
        }
        slot = (slot + 1) & (table->capacity - 1);
    }

    table->links[table->count++] = (Link){
        .offset = (uint32_t)(buffer->len - pool_start),
        .len = (uint32_t)len,
        .hash = hash,
    };
    buffer->len += len;
    *index = table->slots[slot] = (uint32_t)table->count;
    return true;
}

static bool write_link(Terminal *terminal, uint16_t x, uint16_t y, Buffer *buffer,
                       size_t pool_start, LinkTable *links, uint32_t *index)
{
    GhosttyPoint point = {.tag = GHOSTTY_POINT_TAG_VIEWPORT, .value.coordinate = {x, y}};
    GhosttyGridRef ref = {0};
    if (ghostty_terminal_grid_ref(terminal->terminal, point, &ref) != GHOSTTY_SUCCESS)
        return false;

    size_t len;
    GhosttyResult result = ghostty_grid_ref_hyperlink_uri(
        &ref, buffer->data + buffer->len, buffer->capacity - buffer->len, &len);
    if (result == GHOSTTY_OUT_OF_SPACE) {
        if (!reserve(buffer, len)) return false;
        result = ghostty_grid_ref_hyperlink_uri(
            &ref, buffer->data + buffer->len, buffer->capacity - buffer->len, &len);
    }
    return result == GHOSTTY_SUCCESS && intern_link(buffer, pool_start, len, links, index);
}

static bool write_grapheme(GhosttyRenderStateRowCells cells, Buffer *buffer, uint32_t *len)
{
    GhosttyBuffer utf8 = {.ptr = buffer->data + buffer->len, .cap = buffer->capacity - buffer->len};
    GhosttyResult result = ghostty_render_state_row_cells_get(
        cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_GRAPHEMES_UTF8, &utf8);
    if (result == GHOSTTY_OUT_OF_SPACE) {
        if (!reserve(buffer, utf8.len)) return false;
        utf8 = (GhosttyBuffer){.ptr = buffer->data + buffer->len, .cap = buffer->capacity - buffer->len};
        result = ghostty_render_state_row_cells_get(
            cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_GRAPHEMES_UTF8, &utf8);
    }
    if (result != GHOSTTY_SUCCESS) return false;
    buffer->len += utf8.len;
    *len = (uint32_t)utf8.len;
    return true;
}

static uint32_t color_value(GhosttyStyleColor color)
{
    switch (color.tag) {
    case GHOSTTY_STYLE_COLOR_PALETTE: return color.value.palette;
    case GHOSTTY_STYLE_COLOR_RGB:
        return ((uint32_t)color.value.rgb.r << 16) |
               ((uint32_t)color.value.rgb.g << 8) | color.value.rgb.b;
    default: return 0;
    }
}

static bool read_style(GhosttyRenderStateRowCells cells, GhosttyCell raw,
                       GhosttyCellContentTag content, GhosttyStyle *style)
{
    if (ghostty_render_state_row_cells_get(
            cells, GHOSTTY_RENDER_STATE_ROW_CELLS_DATA_STYLE, style) != GHOSTTY_SUCCESS)
        return false;
    /* The erase operations can store a background directly on a blank cell. */
    switch (content) {
    case GHOSTTY_CELL_CONTENT_BG_COLOR_PALETTE:
        style->bg_color.tag = GHOSTTY_STYLE_COLOR_PALETTE;
        return ghostty_cell_get(raw, GHOSTTY_CELL_DATA_COLOR_PALETTE,
                                &style->bg_color.value.palette) == GHOSTTY_SUCCESS;
    case GHOSTTY_CELL_CONTENT_BG_COLOR_RGB:
        style->bg_color.tag = GHOSTTY_STYLE_COLOR_RGB;
        return ghostty_cell_get(raw, GHOSTTY_CELL_DATA_COLOR_RGB,
                                &style->bg_color.value.rgb) == GHOSTTY_SUCCESS;
    default:
        return true;
    }
}

static bool write_cell(Terminal *terminal, GhosttyCell raw, uint16_t x, uint16_t y,
                       Buffer *buffer, size_t cell_start, size_t pool_start, LinkTable *links)
{
    GhosttyCellWide wide;
    GhosttyCellContentTag content;
    bool has_text, has_link;
    const GhosttyCellData keys[] = {
        GHOSTTY_CELL_DATA_WIDE, GHOSTTY_CELL_DATA_CONTENT_TAG,
        GHOSTTY_CELL_DATA_HAS_TEXT, GHOSTTY_CELL_DATA_HAS_HYPERLINK,
    };
    void *values[] = {&wide, &content, &has_text, &has_link};
    if (ghostty_cell_get_multi(raw, sizeof(keys) / sizeof(keys[0]), keys, values, NULL) != GHOSTTY_SUCCESS)
        return false;

    GhosttyStyle style;
    if (!read_style(terminal->cells, raw, content, &style)) return false;
    uint32_t text_offset = 0, text_len = 0, link = 0;
    if (has_text) {
        text_offset = (uint32_t)(buffer->len - pool_start);
        if (!write_grapheme(terminal->cells, buffer, &text_len)) return false;
    }
    if (has_link && !write_link(terminal, x, y, buffer, pool_start, links, &link)) return false;

    uint8_t *cell = buffer->data + cell_start;
    put_u16(cell, x);
    cell[2] = wide == GHOSTTY_CELL_WIDE_WIDE ? 2 : wide == GHOSTTY_CELL_WIDE_SPACER_TAIL ? 0 : 1;
    cell[3] = style.fg_color.tag;
    cell[4] = style.bg_color.tag;
    cell[5] = 0;
    put_u16(cell + 6, style.flags);
    put_u32(cell + 8, color_value(style.fg_color));
    put_u32(cell + 12, color_value(style.bg_color));
    put_u32(cell + 16, link);
    put_u32(cell + 20, text_offset);
    put_u32(cell + 24, text_len);
    return true;
}

static bool write_rows(Terminal *terminal, uint16_t cols, uint16_t rows, size_t dirty_count,
                       Buffer *buffer, size_t pool_start, LinkTable *links)
{
    GhosttyRenderStateRowIterator iterator = terminal->row_iterator;
    if (ghostty_render_state_get(terminal->render, GHOSTTY_RENDER_STATE_DATA_ROW_ITERATOR,
                                 &iterator) != GHOSTTY_SUCCESS)
        return false;

    size_t row_index = 0, cell_index = 0;
    uint16_t y;
    while (ghostty_render_state_row_iterator_next_dirty(iterator, &y)) {
        if (row_index >= dirty_count || y >= rows) return false;
        uint8_t *row = buffer->data + HEADER_BYTES + row_index * ROW_BYTES;
        put_u32(row, y);
        put_u32(row + 4, (uint32_t)cell_index);
        put_u32(row + 8, cols);
        ++row_index;

        GhosttyCellsView raws;
        if (ghostty_render_state_row_get(iterator, GHOSTTY_RENDER_STATE_ROW_DATA_CELLS_RAW,
                                         &raws) != GHOSTTY_SUCCESS || raws.len != cols ||
            ghostty_render_state_row_get(iterator, GHOSTTY_RENDER_STATE_ROW_DATA_CELLS,
                                         &terminal->cells) != GHOSTTY_SUCCESS)
            return false;

        for (uint16_t x = 0; x < cols; ++x, ++cell_index) {
            size_t cell_start = HEADER_BYTES + dirty_count * ROW_BYTES + cell_index * CELL_BYTES;
            if (!ghostty_render_state_row_cells_next(terminal->cells) ||
                !write_cell(terminal, raws.ptr[x], x, y, buffer, cell_start, pool_start, links))
                return false;
        }
    }
    return row_index == dirty_count;
}

static bool serialize(Terminal *terminal, Buffer *buffer)
{
    GhosttyRenderState render = terminal->render;
    if (!render) {
        if (ghostty_render_state_new(NULL, &render) != GHOSTTY_SUCCESS) return false;
        terminal->render = render;
    }
    if (ghostty_render_state_update(render, terminal->terminal) != GHOSTTY_SUCCESS) {
        /* A failed update can consume terminal flags. Rebuild fully on retry. */
        ghostty_render_state_free(render);
        terminal->render = NULL;
        return false;
    }

    uint16_t cols, rows, y;
    GhosttyRenderStateDirty dirty;
    GhosttyTerminalScreen screen;
    GhosttyRenderStateCursor cursor = GHOSTTY_INIT_SIZED(GhosttyRenderStateCursor);
    GhosttyRenderStateRowIterator iterator = terminal->row_iterator;
    if (ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_COLS, &cols) != GHOSTTY_SUCCESS ||
        ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_ROWS, &rows) != GHOSTTY_SUCCESS ||
        ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_DIRTY, &dirty) != GHOSTTY_SUCCESS ||
        ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_CURSOR, &cursor) != GHOSTTY_SUCCESS ||
        ghostty_render_state_get(render, GHOSTTY_RENDER_STATE_DATA_ROW_ITERATOR, &iterator) != GHOSTTY_SUCCESS ||
        ghostty_terminal_get(terminal->terminal, GHOSTTY_TERMINAL_DATA_ACTIVE_SCREEN, &screen) != GHOSTTY_SUCCESS)
        return false;

    size_t dirty_count = 0;
    while (ghostty_render_state_row_iterator_next_dirty(iterator, &y))
        ++dirty_count;

    size_t row_bytes = ROW_BYTES + (size_t)cols * CELL_BYTES;
    if (dirty_count > (UINT32_MAX - HEADER_BYTES) / row_bytes) return false;
    size_t pool_start = HEADER_BYTES + dirty_count * row_bytes;
    if (!reserve(buffer, pool_start)) return false;
    buffer->len = pool_start;

    LinkTable links = {0};
    bool success = write_rows(terminal, cols, rows, dirty_count, buffer, pool_start, &links);
    size_t pool_len = buffer->len - pool_start;
    size_t link_bytes = links.count * LINK_BYTES;
    if (success && reserve(buffer, link_bytes)) {
        /* Insert the link table before the pool. Offsets are pool-relative. */
        uint8_t *link_table = buffer->data + pool_start;
        if (link_bytes) memmove(link_table + link_bytes, link_table, pool_len);
        for (size_t i = 0; i < links.count; ++i) {
            put_u32(link_table + i * LINK_BYTES, links.links[i].offset);
            put_u32(link_table + i * LINK_BYTES + 4, links.links[i].len);
        }
        buffer->len += link_bytes;

        uint8_t *header = buffer->data;
        memset(header, 0, HEADER_BYTES);
        memcpy(header, "PTVT", 4);
        put_u16(header + 4, 1);
        header[6] = (uint8_t)dirty;
        header[7] = screen == GHOSTTY_TERMINAL_SCREEN_ALTERNATE;
        put_u16(header + 8, cols);
        put_u16(header + 10, rows);
        if (cursor.viewport_has_value) {
            put_u16(header + 12, cursor.viewport_x);
            put_u16(header + 14, cursor.viewport_y);
        }
        header[16] = cursor.viewport_has_value && cursor.visible;
        header[17] = (uint8_t)cursor.visual_style;
        put_u32(header + 20, (uint32_t)dirty_count);
        put_u32(header + 24, (uint32_t)(dirty_count * cols));
        put_u32(header + 28, (uint32_t)links.count);
        put_u32(header + 32, (uint32_t)pool_len);
    } else {
        success = false;
    }
    free(links.links);
    free(links.slots);
    return success;
}

int persona_terminal_vt_snapshot(
    persona_terminal_vt_handle handle, int ack_clean, uint8_t **out_buf, size_t *out_len)
{
    if (out_buf) *out_buf = NULL;
    if (out_len) *out_len = 0;
    if (!out_buf || !out_len) return PERSONA_TERMINAL_VT_INVALID;
    Terminal *terminal = acquire_terminal(handle);
    if (!terminal) return PERSONA_TERMINAL_VT_INVALID;

    Buffer buffer = {0};
    bool success = serialize(terminal, &buffer);
    if (success && ack_clean)
        success = ghostty_render_state_clean(terminal->render) == GHOSTTY_SUCCESS;
    release_terminal(terminal);

    if (!success) {
        free(buffer.data);
        return PERSONA_TERMINAL_VT_ERROR;
    }
    *out_buf = buffer.data;
    *out_len = buffer.len;
    return PERSONA_TERMINAL_VT_OK;
}

int persona_terminal_vt_feed_snapshot_to(
    persona_terminal_vt_handle handle, const uint8_t *data, size_t len, int ack_clean,
    bool (*deliver)(void *context, const uint8_t *snapshot, size_t snapshot_len), void *context)
{
    if ((!data && len) || !deliver) return PERSONA_TERMINAL_VT_INVALID;
    Terminal *terminal = acquire_terminal(handle);
    if (!terminal) return PERSONA_TERMINAL_VT_INVALID;

    if (len) ghostty_terminal_vt_write(terminal->terminal, data, len);
    Buffer buffer = {0};
    bool success = serialize(terminal, &buffer) && deliver(context, buffer.data, buffer.len);
    if (success && ack_clean)
        success = ghostty_render_state_clean(terminal->render) == GHOSTTY_SUCCESS;
    release_terminal(terminal);
    free(buffer.data);
    return success ? PERSONA_TERMINAL_VT_OK : PERSONA_TERMINAL_VT_ERROR;
}

void persona_terminal_vt_buffer_free(void *buffer)
{
    free(buffer);
}
