import { DocumentPreviewLimit } from "./document-preview-limits";

function uintLE(bytes: Uint8Array, start: number, width: number) {
  let value = 0;
  for (let index = width - 1; index >= 0; index--) value = value * 256 + bytes[start + index];
  return value;
}

type Frame = { start: number; end: number; size: number };

function decodeFrame(input: Uint8Array, frame: Frame, output: Uint8Array) {
  let cursor = frame.start;
  let written = 0;
  while (cursor < frame.end) {
    const tag = input[cursor++];
    const kind = tag & 3;
    let length = (tag >>> 2) + 1;
    if (kind === 0) {
      if (length > 60) {
        const width = length - 60;
        if (cursor + width > frame.end) throw new DocumentPreviewLimit();
        length = uintLE(input, cursor, width) + 1;
        cursor += width;
      }
      if (cursor + length > frame.end || written + length > output.length) throw new DocumentPreviewLimit();
      output.set(input.subarray(cursor, cursor + length), written);
      cursor += length;
    } else {
      const width = 1 << (kind - 1);
      if (cursor + width > frame.end) throw new DocumentPreviewLimit();
      let offset = uintLE(input, cursor, width);
      cursor += width;
      if (kind === 1) {
        offset += (tag & 224) << 3;
        length = 4 + ((tag >>> 2) & 7);
      }
      if (!offset || offset > written || written + length > output.length) throw new DocumentPreviewLimit();
      for (let index = 0; index < length; index++) output[written + index] = output[written + index - offset];
    }
    written += length;
  }
  if (written !== output.length) throw new DocumentPreviewLimit();
}

export function prepareIwaPart(input: Uint8Array, limit: number) {
  const frames: Frame[] = [];
  let size = 0;
  let cursor = 0;
  while (cursor < input.length) {
    if (frames.length >= 4096 || cursor + 4 > input.length || input[cursor] !== 0) throw new DocumentPreviewLimit();
    const end = cursor + 4 + uintLE(input, cursor + 1, 3);
    cursor += 4;
    if (end > input.length) throw new DocumentPreviewLimit();
    let length = 0;
    let shift = 0;
    let byte: number;
    do {
      if (cursor >= end || shift > 21) throw new DocumentPreviewLimit();
      byte = input[cursor++];
      length += (byte & 127) * 2 ** shift;
      shift += 7;
    } while (byte & 128);
    size += length;
    if (size > limit) throw new DocumentPreviewLimit();
    frames.push({ start: cursor, end, size: length });
    cursor = end;
  }

  const header = [0, 0, 0, 0];
  let length = size;
  while (length >= 128) {
    header.push(128 | (length & 127));
    length >>>= 7;
  }
  header.push(length);
  if (size > 60) {
    const last = size - 1;
    header.push(62 << 2, last & 255, (last >>> 8) & 255, last >>> 16);
  } else if (size) header.push((size - 1) << 2);
  const frameBytes = header.length - 4 + size;
  if (frameBytes > 0xffffff) throw new DocumentPreviewLimit();
  const bytes = new Uint8Array(header.length + size);
  bytes.set(header);
  bytes[1] = frameBytes;
  bytes[2] = frameBytes >>> 8;
  bytes[3] = frameBytes >>> 16;
  let start = header.length;
  for (const frame of frames) {
    decodeFrame(input, frame, bytes.subarray(start, start + frame.size));
    start += frame.size;
  }
  return { bytes, size };
}
