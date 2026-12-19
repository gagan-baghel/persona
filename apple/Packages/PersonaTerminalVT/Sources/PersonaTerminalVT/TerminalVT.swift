import Foundation
import PersonaTerminalVTC

public enum TerminalVTError: Error, Equatable {
    case invalidDimensions
    case invalidScrollback
    case unsupportedABI
    case nativeFailure
}

/// Owns one terminal and its stream parser. Use it from a single isolated context
/// and pass each chunk in stream order, including chunks ending mid-sequence.
public final class TerminalVT {
    private let handle: persona_terminal_vt_handle

    /// Scrollback is measured in physical lines. Zero disables it and nil makes it unlimited.
    public init(cols: Int, rows: Int, maxScrollback: Int? = 0) throws {
        let dimensions = try Self.dimensions(cols: cols, rows: rows)
        if let maxScrollback, maxScrollback < 0 {
            throw TerminalVTError.invalidScrollback
        }
        guard persona_terminal_vt_abi_version() == 1 else {
            throw TerminalVTError.unsupportedABI
        }

        // The imported size_t uses Int. The all-ones bit pattern denotes SIZE_MAX.
        let handle = persona_terminal_vt_create(dimensions.cols, dimensions.rows, maxScrollback ?? -1)
        guard handle != 0 else { throw TerminalVTError.nativeFailure }
        self.handle = handle
    }

    deinit {
        _ = persona_terminal_vt_destroy(handle)
    }

    public func feed(_ data: Data) throws {
        let result = data.withUnsafeBytes { bytes in
            let input = bytes.bindMemory(to: UInt8.self)
            return persona_terminal_vt_feed(handle, input.baseAddress, input.count)
        }
        guard result == PERSONA_TERMINAL_VT_OK.rawValue else { throw TerminalVTError.nativeFailure }
    }

    public func resize(cols: Int, rows: Int) throws {
        let dimensions = try Self.dimensions(cols: cols, rows: rows)
        let result = persona_terminal_vt_resize(handle, dimensions.cols, dimensions.rows)
        guard result == PERSONA_TERMINAL_VT_OK.rawValue else { throw TerminalVTError.nativeFailure }
    }

    public func reset() throws {
        guard persona_terminal_vt_reset(handle) == PERSONA_TERMINAL_VT_OK.rawValue else {
            throw TerminalVTError.nativeFailure
        }
    }

    /// With ackClean enabled, successful native serialization consumes the damage.
    /// The Swift snapshot owns its values and outlives the native serialization buffer.
    public func snapshot(ackClean: Bool = true) throws -> TerminalVTSnapshot {
        var buffer: UnsafeMutablePointer<UInt8>?
        var length = 0
        let result = persona_terminal_vt_snapshot(handle, ackClean ? 1 : 0, &buffer, &length)
        defer { persona_terminal_vt_buffer_free(buffer) }
        guard result == PERSONA_TERMINAL_VT_OK.rawValue, let buffer, length > 0 else {
            throw TerminalVTError.nativeFailure
        }
        return try TerminalVTSnapshot.decode(UnsafeRawBufferPointer(start: buffer, count: length))
    }

    private static func dimensions(cols: Int, rows: Int) throws -> (cols: UInt16, rows: UInt16) {
        guard cols > 0, rows > 0, let cols = UInt16(exactly: cols), let rows = UInt16(exactly: rows) else {
            throw TerminalVTError.invalidDimensions
        }
        return (cols, rows)
    }
}
