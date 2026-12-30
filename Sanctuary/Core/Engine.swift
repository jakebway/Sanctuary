import Foundation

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
        await withCheckedContinuation { done in
            DispatchQueue.global(qos: .utility).async { // walks through the whole video, so not on the shared queue
                let count = Int(pass(id) { SanctuaryKeepCaptions($0) })
                done.resume(returning: count < 0 ? nil : count)
            }
        }
    }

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
