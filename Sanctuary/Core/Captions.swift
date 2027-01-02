import Foundation

struct Caption: Decodable, Identifiable, Equatable {
    struct Timing: Decodable, Equatable { let scale: Double; let shift: Double; let sure: Bool }
    let key: String
    let name: String
    let lang: String
    let source: String // file, inside, added or found
    let synced: Timing?
    var id: String { key }

    var label: String {
        let language = Language.name(lang)
        if source == "added" { return name.isEmpty ? "Captions" : name }
        return language.isEmpty ? (name.isEmpty ? "Captions" : name) : language
    }
}

struct OnlineCaption: Decodable, Identifiable, Equatable {
    let id: String
    let lang: String
    let release: String
    let exact: Bool
}

/// One line on the screen.
struct Cue: Equatable {
    let start: Double, end: Double, text: String, italic: Bool
}

enum Language {
    private static let odd = ["pob": "pt", "zht": "zh", "zhe": "zh", "scc": "sr", "spl": "es", "ell": "el", "nob": "no"] // OpenSubtitles' own codes

    /// "eng", "en" and "en-US" are all "en".
    static func plain(_ code: String) -> String {
        guard !code.isEmpty, code != "und" else { return "" }
        return Locale.Language(identifier: odd[code] ?? code).languageCode?.identifier(.alpha2) ?? code
    }

    static func name(_ code: String) -> String {
        let code = plain(code)
        return code.isEmpty ? "" : Locale.current.localizedString(forLanguageCode: code) ?? code
    }
}

/// The captions of one video. Uses the same files and choices as the website, which keeps them in the engine.
@MainActor
final class CaptionStore: ObservableObject {
    let item: MediaItem
    @Published private(set) var list: [Caption] = []
    @Published private(set) var online: [OnlineCaption]? // nil until they've been looked up
    @Published private(set) var chosen: Caption?
    @Published private(set) var cues: [Cue] = []
    @Published private(set) var busy = ""
    @Published private(set) var problem = ""
    @Published private(set) var automatic = false
    @Published private(set) var size = 1.0
    private(set) var language = "en"
    private var turn = 0
    private(set) var version = 0 // goes up when the words or their timing change
    var wantsWords = false // only for showing them without the player's help

    init(item: MediaItem) { self.item = item }

    var languageName: String { Language.name(language) }

    /// What's here and what was chosen last time, here or on the website. Quick, and looks nothing up.
    func prepare() async {
        await readChoices()
        await readList()
        let before = choices["caption-\(item.id)"] as? String
        let pick = before == "off" ? nil : list.first { $0.key == before } ?? (automatic ? list.first { Language.plain($0.lang) == language } : nil)
        await choose(pick, remember: false)
    }

    /// The same, then checks the timing. If there are none yet, finds some, if that's on and searching is wanted.
    func load(search: Bool) async {
        await prepare()
        if let chosen { await fit(chosen) }
        else if automatic, search, choices["caption-\(item.id)"] as? String != "off" { await find() }
    }

    func shift(of caption: Caption) -> Double { choices["caption-shift-\(item.id)-\(caption.key)"] as? Double ?? 0 }

    func choose(_ caption: Caption?, remember: Bool = true) async {
        turn += 1
        let mine = turn
        chosen = caption
        cues = []
        if remember { await set("caption-\(item.id)", caption?.key ?? "off") }
        guard wantsWords, let caption else { return }
        do {
            let text = String(decoding: try await Engine.ask("GET", "/captions/\(item.id)/\(caption.key)"), as: UTF8.self)
            let shift = shift(of: caption)
            let read = await Task.detached { Self.parse(text, shift: shift) }.value
            if mine == turn { cues = read }
        } catch {
            if mine == turn { chosen = nil; problem = error.localizedDescription }
        }
    }

    /// The ones that came from online or were added. Files of your own and ones inside the video stay.
    func canDelete(_ caption: Caption) -> Bool { caption.source == "found" || caption.source == "added" }

    /// Deletes saved captions. If they were on, others in the same language take over, or they're off for this video.
    func delete(_ caption: Caption) async {
        problem = ""
        do { _ = try await Engine.ask("DELETE", "/api/captions/\(item.id)/\(caption.key)") } catch { problem = error.localizedDescription; return }
        list.removeAll { $0.key == caption.key }
        version += 1
        await set("caption-shift-\(item.id)-\(caption.key)", nil)
        if chosen?.key == caption.key { await choose(list.first { Language.plain($0.lang) == Language.plain(caption.lang) }) }
    }

    func setAutomatic(_ on: Bool) async {
        automatic = on
        await set("caption-auto", on)
        if on, chosen == nil {
            await set("caption-\(item.id)", nil)
            await load(search: true)
        }
    }

    /// Looks up what exists online in the preferred language.
    func lookUp() async {
        guard busy.isEmpty else { return }
        busy = "Looking for \(languageName) captions"
        problem = ""
        defer { busy = "" }
        do {
            struct Answer: Decodable { struct Match: Decodable { let name: String }; let match: Match?; let captions: [OnlineCaption] }
            let answer = try await Engine.ask(Answer.self, "GET", "/api/online/\(item.id)")
            online = answer.captions.filter { Language.plain($0.lang) == language }
            if answer.match == nil { problem = "Couldn't tell which movie this is. Rename it to its real title, then try again." }
            else if online?.isEmpty == true { problem = "No \(languageName) captions found." }
        } catch { problem = error.localizedDescription }
    }

    /// Saves captions from online with the video, and uses them.
    func attach(_ found: OnlineCaption) async throws -> Caption {
        struct Answer: Decodable { let key: String }
        let answer = try await Engine.ask(Answer.self, "POST", "/api/online/\(item.id)/\(found.id)")
        await readList()
        version += 1
        guard let kept = list.first(where: { $0.key == answer.key }) else { throw CocoaError(.fileNoSuchFile) }
        await choose(kept)
        return kept
    }

    func use(_ found: OnlineCaption) async {
        guard busy.isEmpty else { return }
        busy = "Adding captions"
        problem = ""
        do {
            let kept = try await attach(found)
            busy = ""
            if !found.exact { await fit(kept) }
        } catch { busy = ""; problem = error.localizedDescription }
    }

    /// The best ones from online whose timing matches the voices.
    private func find() async {
        await lookUp()
        var first: Caption?
        for found in (online ?? []).prefix(4) {
            guard let kept = try? await attach(found) else { continue }
            let mine = turn
            let timing = found.exact ? nil : await fit(kept)
            guard chosen?.key == kept.key, turn >= mine else { return } // somebody picked something else meanwhile
            if found.exact || timing?.sure != false {
                if let first { await forget(first) }
                return
            }
            if first == nil { first = kept } else { await forget(kept) }
        }
        if let first, chosen?.key != first.key { await choose(first) }
    }

    /// Matches captions to the voices, unless that was done before.
    @discardableResult
    private func fit(_ caption: Caption) async -> Caption.Timing? {
        if caption.source == "inside" { return nil }
        if let done = caption.synced { return done }
        guard let timing = try? await Engine.ask(Caption.Timing.self, "POST", "/api/sync/\(item.id)/\(caption.key)") else { return nil }
        guard timing.sure else { return timing }
        version += 1
        await set("caption-shift-\(item.id)-\(caption.key)", nil)
        if chosen?.key == caption.key { await choose(caption, remember: false) }
        return timing
    }

    private func forget(_ caption: Caption) async {
        _ = try? await Engine.ask("DELETE", "/api/captions/\(item.id)/\(caption.key)")
        list.removeAll { $0.key == caption.key }
        version += 1
    }

    // MARK: Choices, shared with the website

    private var choices: [String: Any] = [:]

    private func readList() async { list = (try? await Engine.ask([Caption].self, "GET", "/api/captions/\(item.id)")) ?? list }

    private func readChoices() async {
        guard let data = try? await Engine.ask("GET", "/api/choices"),
              let all = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return }
        choices = all
        automatic = all["caption-auto"] as? Bool ?? false
        language = all["caption-language"] as? String ?? Language.plain(Locale.preferredLanguages.first ?? "en")
        size = (all["caption-look"] as? [String: Any])?["size"] as? Double ?? 1
    }

    private func set(_ key: String, _ value: Any?) async {
        choices[key] = value
        guard let data = try? JSONSerialization.data(withJSONObject: [key: value ?? NSNull()]) else { return }
        _ = try? await Engine.ask("POST", "/api/choices", String(decoding: data, as: UTF8.self))
    }

    // MARK: Reading

    nonisolated static func parse(_ text: String, shift: Double) -> [Cue] {
        func seconds(_ clock: Substring) -> Double? {
            let parts = clock.split(separator: ":").compactMap { Double($0) }
            return parts.count == 3 ? parts[0] * 3600 + parts[1] * 60 + parts[2] : nil
        }
        return text.replacingOccurrences(of: "\r", with: "").components(separatedBy: "\n\n").compactMap { block in
            let lines = block.split(separator: "\n")
            guard let at = lines.firstIndex(where: { $0.contains(" --> ") }) else { return nil }
            let times = lines[at].components(separatedBy: " --> ")
            guard times.count == 2, let start = seconds(times[0][...]), let end = seconds(times[1].prefix(while: { $0 != " " })), end + shift > 0 else { return nil }
            let raw = lines[(at + 1)...].joined(separator: "\n")
            let words = raw.replacingOccurrences(of: "<[^>]*>", with: "", options: .regularExpression)
                .replacingOccurrences(of: "&lt;", with: "<").replacingOccurrences(of: "&gt;", with: ">")
                .replacingOccurrences(of: "&nbsp;", with: " ").replacingOccurrences(of: "&amp;", with: "&")
            return Cue(start: start + shift, end: end + shift, text: words, italic: raw.hasPrefix("<i>"))
        }
    }
}
