import AVFoundation
import SwiftUI

/// The movies and music on this iPhone.
@MainActor
final class LibraryStore: ObservableObject {
    static let shared = LibraryStore()
    @Published private(set) var items: [MediaItem] = []
    @Published private(set) var adding = false
    @Published private(set) var positions: [String: Position] = [:]

    /// How far somebody got in a video, here or on the website.
    struct Position: Decodable, Equatable { let at: Double; let duration: Double }
    private var coverless: Set<String> = []
    private var drawing = false

    nonisolated static let videoTypes: Set = ["mp4", "m4v", "mov", "mkv", "webm", "ts", "m2ts", "mts", "avi", "wmv", "mpg", "mpeg",
                                               "vob", "flv", "f4v", "3gp", "asf", "divx", "ogv", "rm", "rmvb"]
    nonisolated static let musicTypes: Set = ["mp3", "m4a", "m4b", "aac", "flac", "wav", "ogg", "opus", "wma", "aif", "aiff"]
    nonisolated static let subtitleTypes: Set = ["srt", "vtt", "ass", "ssa"]

    func reload() {
        Task {
            items = await Engine.library()
            await readPositions()
            await drawCovers()
        }
    }

    private func readPositions() async {
        struct Answer: Decodable { let positions: [String: Position] }
        if let answer = try? await Engine.ask(Answer.self, "GET", "/api/library") { positions = answer.positions }
    }

    func position(in item: MediaItem) async -> Double {
        await readPositions()
        return positions[item.id]?.at ?? 0
    }

    func pickFiles() { FilePicker.present { self.add($0) } }

    func pickPhotos() {
        PhotoPicker.present(onStart: { self.adding = true }, onFinish: { self.add($0) })
    }

    func add(_ files: [URL], openedFromAnotherApp: Bool = false) {
        adding = true
        Task {
            let refused = await Task.detached(priority: .userInitiated) { Self.bringIn(files, keepOriginal: openedFromAnotherApp) }.value
            adding = false
            reload()
            if !refused.isEmpty {
                Presenter.alert("Some files weren't added", refused.joined(separator: "\n"))
            }
        }
    }

    func rename(_ item: MediaItem, to title: String) {
        Engine.rename(item.id, to: title)
        reload()
    }

    func delete(_ item: MediaItem) {
        Player.shared.closeIfPlaying(item)
        Lightener.shared.forget(item)
        do {
            try FileManager.default.removeItem(at: Paths.media.appendingPathComponent(item.file))
            for extra in [Paths.art.appendingPathComponent(item.id + ".jpg"), Paths.small.appendingPathComponent(item.id + ".mp4"),
                          Paths.state.appendingPathComponent("captions/" + item.id),
                          Paths.media.appendingPathComponent("Captions/" + item.file)] {
                try? FileManager.default.removeItem(at: extra)
            }
            Engine.rename(item.id, to: "")
        } catch {
            Presenter.alert("Couldn't delete it", error.localizedDescription)
        }
        reload()
    }

    /// Moves files into the library. Returns a line for each one that couldn't be added.
    private nonisolated static func bringIn(_ files: [URL], keepOriginal: Bool) -> [String] {
        var refused: [String] = []
        for file in files {
            let name = file.lastPathComponent, ext = file.pathExtension.lowercased()
            let folder: URL
            if videoTypes.contains(ext) || subtitleTypes.contains(ext) { folder = Paths.movies }
            else if musicTypes.contains(ext) { folder = Paths.music }
            else { refused.append("\(name) isn't a video or song."); continue }
            let scoped = file.startAccessingSecurityScopedResource()
            defer { if scoped { file.stopAccessingSecurityScopedResource() } }
            do {
                let target = Paths.free(name, in: folder)
                if keepOriginal { try FileManager.default.copyItem(at: file, to: target) }
                else { try FileManager.default.moveItem(at: file, to: target) }
            } catch {
                refused.append("\(name): \(error.localizedDescription)")
            }
        }
        return refused
    }

    /// Makes a cover picture for each video that lacks one, one at a time.
    private func drawCovers() async {
        guard !drawing else { return }
        drawing = true
        defer { drawing = false }
        var made = false
        for item in items where item.isVideo && !item.art && !coverless.contains(item.id) {
            let asset = AVURLAsset(url: Paths.media.appendingPathComponent(item.file))
            let maker = AVAssetImageGenerator(asset: asset)
            maker.appliesPreferredTrackTransform = true
            maker.maximumSize = CGSize(width: 640, height: 640)
            coverless.insert(item.id) // iPhones can't look inside MKV files, so don't keep retrying those
            guard let length = try? await asset.load(.duration), length.isNumeric,
                  let picture = try? await maker.image(at: CMTimeMultiplyByFloat64(length, multiplier: 0.1)).image,
                  let jpeg = UIImage(cgImage: picture).jpegData(compressionQuality: 0.75) else { continue }
            try? jpeg.write(to: Paths.art.appendingPathComponent(item.id + ".jpg"), options: .atomic)
            made = true
        }
        if made { items = await Engine.library() }
    }
}
