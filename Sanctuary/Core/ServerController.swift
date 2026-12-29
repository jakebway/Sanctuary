import AppIntents
import Network
import SwiftUI
import UserNotifications

/// One line in the "Has it been running?" list.
struct Interruption: Codable, Identifiable {
    var id = UUID()
    let when: Date
    let length: TimeInterval
    let closed: Bool // true: iOS closed the app; false: iOS only paused it
}

/// Turns the server on and off, and keeps it on.
@MainActor
final class ServerController: ObservableObject {
    static let shared = ServerController()

    @Published private(set) var isOn = false
    @Published private(set) var status = EngineStatus()
    @Published private(set) var since: Date?
    @Published private(set) var interruptions: [Interruption] = []
    /// Whether the public address answered the last time the app tried it over the internet.
    @Published private(set) var reachable: Bool?
    @Published var foreground = true { didSet { if isOn, foreground != oldValue { schedule(); tick() } } }

    private let keeper = BackgroundKeeper()
    private let location = LocationKeeper()
    private let network = NWPathMonitor()
    private var timer: Timer?
    private var lastBeat = Date()
    private var lastAlarm = Date.distantPast
    private var lastCheck = Date.distantPast
    private var failedChecks = 0
    private var reachedOnce = false
    private var asking = false
    private let saved = UserDefaults.standard

    private init() {
        if let data = saved.data(forKey: "interruptions") {
            interruptions = (try? JSONDecoder().decode([Interruption].self, from: data)) ?? []
        }
        network.pathUpdateHandler = { path in
            if path.status == .satisfied, let name = path.availableInterfaces.first?.name { Engine.networkChanged(name) }
        }
        network.start(queue: DispatchQueue(label: "sanctuary.network"))
    }

    var hasBeenOnline: Bool { saved.bool(forKey: "hasBeenOnline") }

    // MARK: On and off

    /// After the app is reopened (by you or by iOS), carry on if the server was left on.
    func restore() {
        guard saved.bool(forKey: "on"), !isOn else { return }
        if let beat = saved.object(forKey: "beat") as? Date, Date().timeIntervalSince(beat) > 60 {
            note(since: beat, closed: true)
        }
        begin()
        since = saved.object(forKey: "since") as? Date ?? Date()
    }

    func start() {
        guard !isOn else { return }
        interruptions = []
        saveInterruptions()
        begin()
        since = Date()
        saved.set(since, forKey: "since")
    }

    private func begin() {
        isOn = true
        saved.set(true, forKey: "on")
        status = EngineStatus(phase: .starting)
        reachable = nil
        failedChecks = 0
        lastCheck = .distantPast
        lastBeat = Date()
        keeper.start()
        location.start()
        Engine.start()
        if let name = network.currentPath.availableInterfaces.first?.name { Engine.networkChanged(name) }
        schedule()
        tick()
    }

    func stop() {
        isOn = false
        saved.set(false, forKey: "on")
        timer?.invalidate()
        timer = nil
        since = nil
        reachable = nil
        status = EngineStatus()
        location.stop()
        cancelAlarm()
        // Close the connection properly before letting iOS pause the app.
        Engine.stop()
        Task {
            _ = await Engine.status()
            if !isOn { keeper.stop() }
        }
    }

    // MARK: The heartbeat

    private func schedule() {
        timer?.invalidate()
        let timer = Timer(timeInterval: foreground ? 2 : 10, repeats: true) { _ in
            MainActor.assumeIsolated { ServerController.shared.tick() }
        }
        timer.tolerance = foreground ? 0.3 : 2
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
    }

    private func tick() {
        guard isOn else { return }
        keeper.resume()
        let now = Date()
        if now.timeIntervalSince(lastBeat) > 60 { // the app was frozen, so its connections are dead
            note(since: lastBeat, closed: false)
            Engine.reconnect()
        }
        lastBeat = now
        saved.set(now, forKey: "beat")
        if now.timeIntervalSince(lastAlarm) > 60 { armAlarm() }
        guard !asking else { return }
        asking = true
        Task {
            let new = await Engine.status()
            asking = false
            guard isOn else { return }
            if new.phase != status.phase { phaseChanged(to: new.phase) }
            status = new
            if new.phase == .online, now.timeIntervalSince(lastCheck) > (reachable == true ? 300 : 20) { await check(new.url) }
        }
    }

    private func phaseChanged(to phase: EngineStatus.Phase) {
        Presenter.closeWeb() // that setup step is finished
        if phase == .online { saved.set(true, forKey: "hasBeenOnline") }
    }

    /// Visits our own address over the internet, the way a browser elsewhere would.
    private func check(_ address: String) async {
        lastCheck = Date()
        guard let url = URL(string: address + "/healthz") else { return }
        let request = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 20)
        let answer = try? await URLSession.shared.data(for: request)
        guard isOn else { return }
        if let answer, String(data: answer.0, encoding: .utf8) == "sanctuary ok" {
            reachable = true
            reachedOnce = true
            failedChecks = 0
        } else {
            reachable = false
            failedChecks += 1
            // A brand-new address can take minutes to work. One that worked before is worth reconnecting.
            if reachedOnce, failedChecks % 5 == 0 { Engine.reconnect() }
        }
    }

    private func note(since beat: Date, closed: Bool) {
        interruptions.insert(Interruption(when: beat, length: Date().timeIntervalSince(beat), closed: closed), at: 0)
        interruptions = Array(interruptions.prefix(30))
        saveInterruptions()
    }

    private func saveInterruptions() { saved.set(try? JSONEncoder().encode(interruptions), forKey: "interruptions") }

    // MARK: Extra protection

    var locationEnabled: Bool {
        get { LocationKeeper.enabled }
        set {
            objectWillChange.send()
            LocationKeeper.enabled = newValue
            if newValue, isOn { location.start() } else { location.stop() }
        }
    }

    var hum: Bool {
        get { BackgroundKeeper.hum }
        set {
            objectWillChange.send()
            BackgroundKeeper.hum = newValue
            if isOn { keeper.rebuild() }
        }
    }

    // MARK: "Sanctuary stopped" alert
    // While running, the app keeps pushing back an alert set for four minutes from now.
    // If iOS closes the app, nobody pushes it back, so it appears.

    var alertEnabled: Bool { saved.bool(forKey: "alert") }

    func setAlert(_ on: Bool) {
        Task {
            var allowed = false
            if on {
                allowed = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound])) ?? false
                if !allowed { Presenter.alert("Notifications are off", "To get this alert, open the Settings app, tap Apps, then Sanctuary, and allow notifications.") }
            }
            objectWillChange.send()
            saved.set(allowed, forKey: "alert")
            if allowed, isOn { armAlarm() } else { cancelAlarm() }
        }
    }

    private func armAlarm() {
        lastAlarm = Date()
        guard alertEnabled else { return }
        let content = UNMutableNotificationContent()
        content.title = "Sanctuary stopped"
        content.body = "iOS closed or paused it. Tap to turn it back on."
        content.sound = .default
        let trigger = UNTimeIntervalNotificationTrigger(timeInterval: 240, repeats: false)
        UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "stopped", content: content, trigger: trigger))
    }

    private func cancelAlarm() {
        lastAlarm = .distantPast
        UNUserNotificationCenter.current().removePendingNotificationRequests(withIdentifiers: ["stopped"])
        UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ["stopped"])
    }
}

/// Layer 3: "Start Sanctuary" in the Shortcuts app. Being an audio action, iOS lets it start the server without
/// opening the app, so an automation such as "When my iPhone starts charging" can bring it back.
struct StartSanctuary: AudioPlaybackIntent {
    static let title: LocalizedStringResource = "Start Sanctuary"
    static let description = IntentDescription("Turns on your media server.")

    @MainActor
    func perform() async throws -> some IntentResult {
        ServerController.shared.start()
        return .result()
    }
}

struct SanctuaryShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: StartSanctuary(), phrases: ["Start \(.applicationName)"], shortTitle: "Start Sanctuary", systemImageName: "play.circle")
    }
}
