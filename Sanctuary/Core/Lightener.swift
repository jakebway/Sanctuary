import SwiftUI
import UIKit

/// Makes every video lighter by itself, one at a time, whichever way it got into the library. The lighter version takes
/// the place of the original.
/// Shrinker does the work. This decides what's next and when it's a good moment.
@MainActor
final class Lightener: ObservableObject {
    static let shared = Lightener()

    /// The video being worked on, and how far along it is.
    @Published private(set) var current: (id: String, done: Double)?
    @Published private(set) var waitsForRoom = false

    /// A browser that was used lately can't play lighter versions, so the originals have to stay.
    @Published private(set) var waitsForBrowser = false

    private let workshop = Paths.state.appendingPathComponent("Lighter", isDirectory: true)
    private var shrinker: Shrinker?
    private var running = false
    private var failures: [String: Int] = [:]

    /// Videos that can't or needn't get lighter: id -> size, so a different file under the same name gets its chance.
    private var skipped: [String: Int] {
        get { UserDefaults.standard.dictionary(forKey: "lighter.skipped") as? [String: Int] ?? [:] }
        set { UserDefaults.standard.set(newValue, forKey: "lighter.skipped") }
    }

    /// Call once at launch. Looks for new videos every minute, because they can also arrive through the Files app.
    func start() {
        guard !running else { return }
        running = true
        UIDevice.current.isBatteryMonitoringEnabled = true
        if !UserDefaults.standard.bool(forKey: "lighter.begun") {
            // Earlier versions made 720p copies here.
            for old in (try? FileManager.default.contentsOfDirectory(at: Paths.small, includingPropertiesForKeys: nil)) ?? [] {
                try? FileManager.default.removeItem(at: old)
            }
            UserDefaults.standard.set(true, forKey: "lighter.begun")
        }
        findLightened()
        Task {
            while true {
                await replaceFinished()
                await rest()
            }
        }
        Task {
            while true {
                // Two versions of everything would only fill up the phone, so make more once the originals can go.
                if isGoodMoment, !waitsForBrowser, let item = await next() { await lighten(item) } else { await rest() }
            }
        }
    }

    /// The video is being deleted.
    func forget(_ item: MediaItem) {
        if current?.id == item.id { shrinker?.stop() }
        try? FileManager.default.removeItem(at: workshop.appendingPathComponent(item.id))
        skipped[item.id] = nil
    }

    private var isGoodMoment: Bool {
        let phone = UIDevice.current, plugged = phone.batteryState == .charging || phone.batteryState == .full
        let info = ProcessInfo.processInfo
        return !Player.shared.isOpen && !info.isLowPowerModeEnabled && info.thermalState.rawValue <= ProcessInfo.ThermalState.fair.rawValue
            && (plugged || phone.batteryLevel < 0 || phone.batteryLevel > 0.3)
    }

    private func next() async -> MediaItem? {
        for item in await Engine.library() {
            guard item.isVideo, item.small == 0, ["mp4", "m4v", "mov"].contains(item.ext), skipped[item.id] != Int(item.size) else { continue }
            let file = Paths.media.appendingPathComponent(item.file)
            let changed = (try? file.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? nil
            if let changed, abs(changed.timeIntervalSinceNow) < 30 { continue } // may still be arriving
            return item
        }
        return nil
    }

    private func lighten(_ item: MediaItem) async {
        let source = Paths.media.appendingPathComponent(item.file), target = Paths.small.appendingPathComponent(item.id + ".mp4")
        do {
            let plan = try await Shrinker.plan(source)
            let room = (try? Paths.state.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]).volumeAvailableCapacityForImportantUsage) ?? nil
            waitsForRoom = room.map { $0 < plan.expected * 5 / 2 + 1_000_000_000 } ?? false // the pieces and the result, for a moment
            guard !waitsForRoom else { return await rest() }
            let shrinker = Shrinker(source: source, folder: workshop.appendingPathComponent(item.id))
            self.shrinker = shrinker
            current = (item.id, 0)
            defer { current = nil; self.shrinker = nil }
            try await shrinker.run(plan, to: target) { done in
                Task { @MainActor in
                    if let now = self.current, now.id == item.id, done - now.done >= 0.01 { self.current = (item.id, done) }
                    if !self.isGoodMoment { shrinker.stop() } // goes on from here later
                }
            }
            guard FileManager.default.fileExists(atPath: source.path) else { // deleted meanwhile
                try? FileManager.default.removeItem(at: target)
                return
            }
            LibraryStore.shared.reload()
        } catch Shrinker.Trouble.notWorthIt, Shrinker.Trouble.unreadable {
            skipped[item.id] = Int(item.size)
        } catch Shrinker.Trouble.stopped {
            await rest()
        } catch {
            // iOS may take the video encoder away while Sanctuary is in the background. That's no reason to give up.
            if UIApplication.shared.applicationState == .active { failures[item.id, default: 0] += 1 }
            if failures[item.id, default: 0] >= 3 { skipped[item.id] = Int(item.size) }
            await rest()
        }
    }

    private func rest() async { try? await Task.sleep(nanoseconds: 60_000_000_000) }

    // MARK: Taking the original's place

    private func replaceFinished() async {
        let status = await Engine.status()
        // Deleting can't be undone, so first make sure that every browser in use can play what's left.
        if status.phase != .off { waitsForBrowser = (status.without ?? 0) > 0 }
        let finished = await Engine.library().filter { $0.small > 0 }
        guard !waitsForBrowser, (status.players ?? 0) > 0, status.watching == 0, !Player.shared.isOpen else { return }
        for item in finished {
            guard let plan = try? await Shrinker.plan(Paths.media.appendingPathComponent(item.file)), !plan.hasTVCaptions else { continue }
            let lighter = Paths.small.appendingPathComponent(item.id + ".mp4")
            guard await Shrinker.isComplete(lighter, plan) else { // make it again
                try? FileManager.default.removeItem(at: lighter)
                continue
            }
            if plan.subtitles > 0 {
                guard let saved = await Engine.keepCaptions(item.id), saved >= plan.subtitles else { continue }
            }
            guard await Engine.status().watching == 0, !Player.shared.isOpen else { return }
            replace(item)
            LibraryStore.shared.reload()
        }
    }

    /// id -> size of the videos whose place was taken. The library reads this for the "Lightened" tag.
    private var record: [String: Int] {
        get { (try? JSONDecoder().decode([String: Int].self, from: Data(contentsOf: recordFile))) ?? [:] }
        set { try? JSONEncoder().encode(newValue).write(to: recordFile, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication]) }
    }
    private let recordFile = Paths.state.appendingPathComponent("lightened.json")

    private func note(_ id: String, _ file: URL) {
        if let size = try? FileManager.default.attributesOfItem(atPath: file.path)[.size] as? Int { record[id] = size }
    }

    /// The first version that replaced originals didn't keep a record. This recognizes its work, once.
    private func findLightened() {
        guard !FileManager.default.fileExists(atPath: recordFile.path) else { return }
        record = [:]
        Task {
            for item in await Engine.library() where item.isVideo && item.small == 0 && ["mp4", "m4v", "mov"].contains(item.ext) {
                let file = Paths.media.appendingPathComponent(item.file)
                guard let handle = try? FileHandle(forReadingFrom: file), let start = try? handle.read(upToCount: 65536) else { continue }
                try? handle.close()
                let has = { (text: String) in start.range(of: Data(text.utf8)) != nil }
                if has("ftypmp42"), has("Core Media Video"), has("hvc1") { note(item.id, file) }
            }
            LibraryStore.shared.reload()
        }
    }

    /// Keeps the name, so the title, captions and your place in it stay.
    private func replace(_ item: MediaItem) {
        let original = Paths.media.appendingPathComponent(item.file), lighter = Paths.small.appendingPathComponent(item.id + ".mp4")
        let added = try? FileManager.default.attributesOfItem(atPath: original.path)[.modificationDate]
        guard (try? FileManager.default.replaceItemAt(original, withItemAt: lighter)) != nil else { return }
        note(item.id, original)
        if let added { try? FileManager.default.setAttributes([.modificationDate: added], ofItemAtPath: original.path) } // keeps its place in the library
    }
}
