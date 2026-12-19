#if os(iOS)
import Accelerate
import SwiftUI

/// Low-rate, read-only RFB picture. It has one current frame and runs only while the preview is attached.
/// Authentication is the screen viewer's existing sign-in. There is no input or PiP session.
struct ScreenSharePreview: View {
    @Environment(AppModel.self) private var model
    @State private var frame: PreviewFrame?
    @State private var connecting = true
    let ref: MachineRef

    var body: some View {
        RoundedRectangle(cornerRadius: Theme.Radius.card)
            .fill(Theme.Fill.well)
            .aspectRatio(16.0 / 9.0, contentMode: .fit)
            .overlay {
                if let frame {
                    Image(decorative: frame.image, scale: 1)
                        .resizable()
                        .scaledToFit()
                } else if connecting {
                    ProgressView()
                } else {
                    Text("Open the screen to view it")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .multilineTextAlignment(.center)
                        .padding(Theme.Space.m)
                }
            }
            .clipShape(.rect(cornerRadius: Theme.Radius.card))
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilityTitle)
            .accessibilityIdentifier(frame == nil ? "assistant-profile-screen-placeholder" : "assistant-profile-screen-preview")
            .task(id: ref) { await showPreview() }
    }

    private var accessibilityTitle: Text {
        if frame != nil { Text("Live screen preview") }
        else if connecting { Text("Connecting… [Connection Status ee9ebe]") }
        else { Text("Open the screen to view it") }
    }

    private func showPreview() async {
        frame = nil
        connecting = true
        guard let api = model.api(ref.group) else {
            connecting = false
            return
        }
        let machine = ref
        // A preview only needs the existing VNC relay. The full screen negotiates video and direct routes.
        let transport = RFBWebSocket(api: api, machine: machine.id, port: model.screenPort(machine), pair: RFBWebSocket.newPair())
        let client = RFBClient(transport: transport, updateInterval: .milliseconds(500)) {
            ScreenCredentials.load(machine).map { .init(account: $0.account, password: $0.password) }
        }
        let (frames, sink) = AsyncStream.makeStream(of: PreviewFrame.self, bufferingPolicy: .bufferingNewest(1))
        client.onFrame = { framebuffer, _ in
            if let frame = PreviewFrame(framebuffer) { sink.yield(frame) }
        }
        client.onState = { state in
            switch state {
            case .refused, .failed, .closed: sink.finish()
            default: break
            }
        }
        let deadline = Task {
            try await Task.sleep(for: .seconds(8))
            sink.finish()
        }
        client.start()
        defer {
            deadline.cancel()
            client.close()
        }
        for await picture in frames {
            guard !Task.isCancelled else { break }
            deadline.cancel()
            frame = picture
            connecting = false
        }
        if !Task.isCancelled {
            frame = nil
            connecting = false
        }
    }
}

/// RFB passes this callback a framebuffer on its receive task. Downsample directly from it before handing the
/// UI an immutable Core Graphics image. No original-sized copy is kept to draw the preview.
nonisolated private struct PreviewFrame: @unchecked Sendable {
    let image: CGImage

    init?(_ frame: RFBFramebuffer) {
        guard frame.width > 1, frame.height > 1 else { return nil }
        let maxSide = 640
        let scale = min(1, Double(maxSide) / Double(max(frame.width, frame.height)))
        let width = max(1, Int(Double(frame.width) * scale))
        let height = max(1, Int(Double(frame.height) * scale))
        let rowBytes = width * 4
        var input = vImage_Buffer(data: frame.pixels, height: vImagePixelCount(frame.height),
                                  width: vImagePixelCount(frame.width), rowBytes: frame.bytesPerRow)
        var data = Data(count: rowBytes * height)
        let error = data.withUnsafeMutableBytes { bytes in
            var output = vImage_Buffer(data: bytes.baseAddress, height: vImagePixelCount(height),
                                       width: vImagePixelCount(width), rowBytes: rowBytes)
            return vImageScale_ARGB8888(&input, &output, nil, vImage_Flags(kvImageNoFlags))
        }
        guard error == kvImageNoError, let provider = CGDataProvider(data: data as CFData) else { return nil }
        let format = CGBitmapInfo.byteOrder32Little.union(CGBitmapInfo(rawValue: CGImageAlphaInfo.noneSkipFirst.rawValue))
        guard let image = CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32, bytesPerRow: rowBytes,
                                  space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: format, provider: provider,
                                  decode: nil, shouldInterpolate: true, intent: .defaultIntent) else { return nil }
        self.image = image
    }
}
#endif
