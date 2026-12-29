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
    var isVideo: Bool { kind == "video" }
}

/// Talks to the Go half. Everything runs in order on one background queue, so the screen never waits for it.
enum Engine {
    private static let queue = DispatchQueue(label: "sanctuary.engine")

    static func start() {
        let config = ["mediaDir": Paths.media.path, "artDir": Paths.art.path, "stateDir": Paths.state.path,
                      "password": Secrets.shared.password, "secret": Secrets.shared.secret]
        guard let data = try? JSONEncoder().encode(config), let json = String(data: data, encoding: .utf8) else { return }
        queue.async { pass(json) { SanctuaryStart($0) } }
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
        let (media, art) = (Paths.media.path, Paths.art.path)
        return await read([MediaItem].self) { pass(media) { m in pass(art) { a in SanctuaryLibrary(m, a) } } } ?? []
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
