import AVFoundation
import UIKit

/// Makes smaller copies of videos for slow connections: 720p at about 2.6 megabits a second, one at a time.
@MainActor
final class SmallCopyMaker: ObservableObject {
    static let shared = SmallCopyMaker()
    private static let bitsPerSecond = 2_600_000.0

    /// Item id -> how far along it is, 0 while waiting its turn.
    @Published private(set) var progress: [String: Double] = [:]
    private var line: [MediaItem] = []
    private var session: AVAssetExportSession?
    private var working = false

    func make(_ item: MediaItem) {
        guard progress[item.id] == nil else { return }
        guard ["mp4", "m4v", "mov"].contains(item.ext) else {
            Presenter.alert("This one can't be made smaller", "iPhones can only convert MP4 and MOV videos. This is \(item.ext == "mkv" ? "an" : "a") \(item.ext.uppercased()) file.")
            return
        }
        progress[item.id] = 0
        line.append(item)
        carryOn()
    }

    func cancel(_ item: MediaItem) {
        progress[item.id] = nil
        if working, line.first?.id == item.id { session?.cancelExport() } else { line.removeAll { $0.id == item.id } }
    }

    /// Works through the line. Also called when the app is opened, since iOS may stop a conversion in the background.
    func carryOn() {
        guard !working, !line.isEmpty else { return }
        working = true
        Task {
            while let item = line.first {
                let finished = await convert(item)
                if !finished, progress[item.id] != nil { break } // interrupted: try again when the app is open
                line.removeAll { $0.id == item.id }
                progress[item.id] = nil
            }
            working = false
        }
    }

    /// False if it was stopped partway.
    private func convert(_ item: MediaItem) async -> Bool {
        let asset = AVURLAsset(url: Paths.media.appendingPathComponent(item.file))
        guard let length = try? await asset.load(.duration), length.isNumeric, length.seconds > 0,
              let session = AVAssetExportSession(asset: asset, presetName: AVAssetExportPreset1280x720) else {
            Presenter.alert("Couldn't make a smaller copy", "The iPhone can't read \u{201C}\(item.title)\u{201D}.")
            return true
        }
        let limit = Int64(length.seconds * Self.bitsPerSecond / 8)
        guard limit < item.size * 8 / 10 else {
            Presenter.alert("Already small", "\u{201C}\(item.title)\u{201D} is about as small as a smaller copy would be.")
            return true
        }
        let draft = FileManager.default.temporaryDirectory.appendingPathComponent(item.id + ".mp4")
        try? FileManager.default.removeItem(at: draft)
        session.outputURL = draft
        session.outputFileType = .mp4
        session.shouldOptimizeForNetworkUse = true
        session.fileLengthLimit = limit
        self.session = session
        let meter = Task {
            while !Task.isCancelled {
                if progress[item.id] != nil { progress[item.id] = Double(session.progress) }
                try? await Task.sleep(nanoseconds: 700_000_000)
            }
        }
        await session.export()
        meter.cancel()
        self.session = nil
        guard progress[item.id] != nil else { // cancelled by the person
            try? FileManager.default.removeItem(at: draft)
            return true
        }
        if session.status == .completed {
            let place = Paths.small.appendingPathComponent(item.id + ".mp4")
            try? FileManager.default.removeItem(at: place)
            do { try FileManager.default.moveItem(at: draft, to: place) } catch {
                Presenter.alert("Couldn't save the smaller copy", error.localizedDescription)
            }
            LibraryStore.shared.reload()
            return true
        }
        try? FileManager.default.removeItem(at: draft)
        let interrupted = (session.error as? AVError)?.code == .operationInterrupted || UIApplication.shared.applicationState != .active
        if interrupted {
            progress[item.id] = 0
            return false
        }
        Presenter.alert("Couldn't make a smaller copy", session.error?.localizedDescription ?? "The iPhone stopped partway.")
        return true
    }
}
