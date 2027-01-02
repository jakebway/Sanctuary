import Foundation
import VideoToolbox

/// What the Go half reports. See Status in Engine/node/node.go.
struct EngineStatus: Decodable, Equatable {
    enum Phase: String, Decodable { case off, starting, signin, approve, enable, certificate, online, retrying }
    var phase: Phase = .off
    var link = ""
    var url = ""
    var problem = ""
    var linked = false
    var reach: String? // "yes" or "no" once the address has been tried from the internet
    var why: String?
    var bytes: Int64 = 0
    var watching = 0
    var players: Int? // browsers that used the website in the last month
    var without: Int? // of those, how many can't play the lighter versions

    var reachable: Bool? { reach == "yes" ? true : reach == "no" ? false : nil }
}

struct MediaItem: Decodable, Identifiable, Equatable {
    let id: String
    let title: String
    let file: String
    let kind: String
    let ext: String
    let size: Int64
    let art: Bool
    let small: Int64 // size of the lighter version while the original is still there, otherwise 0
    let lightened: Bool?
    var currentSize: Int64 { small > 0 ? small : size }
    var isVideo: Bool { kind == "video" }
}

/// Talks to the Go half. Everything runs in order on one background queue, so the screen never waits for it.
enum Engine {
    private static let queue = DispatchQueue(label: "sanctuary.engine")

    private static var config: String {
        let all = ["mediaDir": Paths.media.path, "artDir": Paths.art.path, "smallDir": Paths.small.path, "stateDir": Paths.state.path,
                   "password": Secrets.shared.password, "secret": Secrets.shared.secret]
        return (try? JSONEncoder().encode(all)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
    }

    static func start() {
        let config = Engine.config
        queue.async { pass(config) { SanctuaryStart($0) } }
    }

    static func stop() { queue.async { SanctuaryStop() } }
    static func reconnect() { queue.async { SanctuaryReconnect() } }
    static func networkChanged(_ interface: String) { queue.async { pass(interface) { SanctuaryNetworkChanged($0) } } }
    static func passwordChanged() {
        let (secret, password) = (Secrets.shared.secret, Secrets.shared.password)
        queue.async { pass(secret) { s in pass(password) { p in SanctuarySetPassword(s, p) } } }
    }

    static func status() async -> EngineStatus {
        await read(EngineStatus.self) { SanctuaryStatus() } ?? EngineStatus()
    }

    static func library() async -> [MediaItem] {
        let config = Engine.config
        return await read([MediaItem].self) { pass(config) { SanctuaryLibrary($0) } } ?? []
    }

    /// An empty title goes back to the file's own name.
    static func rename(_ id: String, to title: String) {
        let config = Engine.config
        queue.async { pass(config) { c in pass(id) { i in pass(title) { t in SanctuaryRename(c, i, t) } } } }
    }

    /// Saves the captions inside a video as files. Returns how many there were, or nil if it didn't work.
    static func keepCaptions(_ id: String) async -> Int? {
        let config = Engine.config
        return await withCheckedContinuation { done in
            DispatchQueue.global(qos: .utility).async { // walks through the whole video, so not on the shared queue
                let count = Int(pass(config) { c in pass(id) { SanctuaryKeepCaptions(c, $0) } })
                done.resume(returning: count < 0 ? nil : count)
            }
        }
    }

    /// Does what the website does: captions, choices and watch positions. Works while the server is off too.
    static func ask(_ method: String, _ path: String, _ body: String = "") async throws -> Data {
        struct Answer: Decodable { let code: Int; let text: String }
        struct Refusal: LocalizedError { let errorDescription: String? }
        let config = Engine.config
        let answer: Answer? = await withCheckedContinuation { done in
            DispatchQueue.global(qos: .userInitiated).async { // some of it takes a minute, so not on the shared queue
                let text = pass(config) { c in pass(method) { m in pass(path) { p in pass(body) { b in SanctuaryAsk(c, m, p, b) } } } }
                guard let text else { return done.resume(returning: nil) }
                defer { SanctuaryFree(text) }
                done.resume(returning: try? JSONDecoder().decode(Answer.self, from: Data(bytes: text, count: strlen(text))))
            }
        }
        guard let answer, (200..<300).contains(answer.code) else {
            throw Refusal(errorDescription: answer?.text.trimmingCharacters(in: .whitespacesAndNewlines) ?? "Something went wrong.")
        }
        return Data(answer.text.utf8)
    }

    static func ask<T: Decodable>(_ type: T.Type, _ method: String, _ path: String, _ body: String = "") async throws -> T {
        try JSONDecoder().decode(type, from: await ask(method, path, body))
    }

    /// The address where Apple's player can play a file that it can't open itself, or that has captions for its menu.
    static func openReel(_ file: URL, id: String, captions: [ReelCaption]) async throws -> URL {
        let list = (try? JSONEncoder().encode(captions)).map { String(decoding: $0, as: UTF8.self) } ?? "[]"
        let config = Engine.config, av1: Int32 = VTIsHardwareDecodeSupported(kCMVideoCodecType_AV1) ? 1 : 0
        struct Answer: Decodable { let url: String?; let error: String? }
        struct Refusal: LocalizedError { let errorDescription: String? }
        let answer: Answer? = await withCheckedContinuation { done in
            DispatchQueue.global(qos: .userInitiated).async {
                let text = pass(config) { c in pass(id) { i in pass(file.path) { f in pass(list) { l in SanctuaryReelOpen(c, i, f, av1, l) } } } }
                guard let text else { return done.resume(returning: nil) }
                defer { SanctuaryFree(text) }
                done.resume(returning: try? JSONDecoder().decode(Answer.self, from: Data(bytes: text, count: strlen(text))))
            }
        }
        guard let url = answer?.url.flatMap(URL.init(string:)) else { throw Refusal(errorDescription: answer?.error ?? "Something went wrong.") }
        return url
    }

    static func closeReel() { DispatchQueue.global(qos: .utility).async { SanctuaryReelClose() } }

    private static func pass<T>(_ text: String, _ body: (UnsafeMutablePointer<CChar>) -> T) -> T {
        let copy = strdup(text)!
        defer { free(copy) }
        return body(copy)
    }

    private static func read<T: Decodable>(_ type: T.Type, _ call: @escaping () -> UnsafeMutablePointer<CChar>?) async -> T? {
        await withCheckedContinuation { done in
            queue.async {
                guard let text = call() else { return done.resume(returning: nil) }
                defer { SanctuaryFree(text) }
                done.resume(returning: try? JSONDecoder().decode(T.self, from: Data(bytes: text, count: strlen(text))))
            }
        }
    }
}

/// One line in the player's own Subtitles menu.
struct ReelCaption: Encodable, Equatable {
    let key: String, name: String, language: String, chosen: Bool, apart: Bool, shift: Double
}
