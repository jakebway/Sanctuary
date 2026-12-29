import AVFoundation
import CoreLocation
import UIKit

/// Layer 1: keeps the app running while you use other apps or lock the phone, by playing silence (mixed with
/// whatever else you listen to). iOS pauses the app seconds after the sound stops, so anything that can stop it
/// restarts it. Approach learned from devxoul/nothering (MIT License, (c) 2026 Jeon Suyeol).
@MainActor
final class BackgroundKeeper {
    private var engine: AVAudioEngine?
    private var observers: [NSObjectProtocol] = []

    /// A barely audible hum instead of pure silence. iOS sometimes gives up on apps that stay silent for hours.
    static var hum: Bool {
        get { UserDefaults.standard.bool(forKey: "hum") }
        set { UserDefaults.standard.set(newValue, forKey: "hum") }
    }

    func start() {
        guard observers.isEmpty else { return resume() }
        let center = NotificationCenter.default
        func watch(_ name: Notification.Name, _ action: @escaping @MainActor (Notification) -> Void) {
            observers.append(center.addObserver(forName: name, object: nil, queue: .main) { note in
                MainActor.assumeIsolated { action(note) }
            })
        }
        // A call, alarm or Siri took the sound. Ask for a little extra time, then carry on when it's over.
        watch(AVAudioSession.interruptionNotification) { [weak self] note in
            let ended = note.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt == AVAudioSession.InterruptionType.ended.rawValue
            if ended { self?.resume() } else { self?.borrowTime() }
        }
        // Headphones, a car or a speaker connected, which stops the sound engine.
        watch(.AVAudioEngineConfigurationChange) { [weak self] _ in self?.resume() }
        // iOS restarted its sound system: everything has to be made again.
        watch(AVAudioSession.mediaServicesWereResetNotification) { [weak self] _ in self?.rebuild() }
        resume()
    }

    /// Restarts the sound if it isn't playing. Called every few seconds, because iOS doesn't always say when it stopped.
    func resume() {
        guard !observers.isEmpty, engine?.isRunning != true else { return }
        do {
            let session = AVAudioSession.sharedInstance()
            try session.setCategory(.playback, options: .mixWithOthers)
            try? session.setPreferredIOBufferDuration(0.1) // wakes the phone less often
            try session.setActive(true)
            let engine = engine ?? Self.makeEngine(hum: Self.hum)
            self.engine = engine
            try engine.start()
        } catch {
            engine = nil // try again with a fresh one next time
        }
    }

    func rebuild() {
        engine?.stop()
        engine = nil
        resume()
    }

    func stop() {
        observers.forEach(NotificationCenter.default.removeObserver)
        observers = []
        engine?.stop()
        engine = nil
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    }

    private func borrowTime() {
        var task = UIBackgroundTaskIdentifier.invalid
        task = UIApplication.shared.beginBackgroundTask { UIApplication.shared.endBackgroundTask(task) }
        DispatchQueue.main.asyncAfter(deadline: .now() + 25) { UIApplication.shared.endBackgroundTask(task) }
    }

    private static func makeEngine(hum: Bool) -> AVAudioEngine {
        let engine = AVAudioEngine()
        let format = AVAudioFormat(standardFormatWithSampleRate: 44100, channels: 1)!
        var level: Float = 0, seed: UInt32 = 0x9E37_79B9
        let source = AVAudioSourceNode(format: format) { _, _, count, buffers in
            for buffer in UnsafeMutableAudioBufferListPointer(buffers) {
                guard let samples = buffer.mData?.assumingMemoryBound(to: Float.self) else { continue }
                for i in 0..<Int(count) {
                    guard hum else { samples[i] = 0; continue }
                    seed ^= seed << 13; seed ^= seed >> 17; seed ^= seed << 5
                    level = (level + 0.02 * Float(Int32(bitPattern: seed)) * 0x1p-31) / 1.02
                    samples[i] = level * 0.05
                }
            }
            return noErr
        }
        engine.attach(source)
        engine.connect(source, to: engine.mainMixerNode, format: format)
        return engine
    }
}

/// Layer 2 (optional): a very coarse, low-power location request. iOS keeps apps that use location awake, even
/// during phone calls when layer 1 is silenced. With "Always" allowed, iOS also reopens the app after closing it,
/// the next time the phone moves a fair distance. The location itself is thrown away.
@MainActor
final class LocationKeeper: NSObject, CLLocationManagerDelegate {
    private var manager: CLLocationManager?

    static var enabled: Bool {
        get { UserDefaults.standard.bool(forKey: "location") }
        set { UserDefaults.standard.set(newValue, forKey: "location") }
    }

    func start() {
        guard Self.enabled, manager == nil else { return }
        let manager = CLLocationManager()
        manager.delegate = self
        manager.desiredAccuracy = kCLLocationAccuracyThreeKilometers
        manager.distanceFilter = 3000
        manager.pausesLocationUpdatesAutomatically = false
        self.manager = manager
        begin()
    }

    func stop() {
        manager?.stopUpdatingLocation()
        manager?.stopMonitoringSignificantLocationChanges()
        manager = nil
    }

    private func begin() {
        guard let manager else { return }
        switch manager.authorizationStatus {
        case .notDetermined:
            manager.requestWhenInUseAuthorization()
        case .authorizedWhenInUse, .authorizedAlways:
            if manager.authorizationStatus == .authorizedWhenInUse { manager.requestAlwaysAuthorization() }
            manager.allowsBackgroundLocationUpdates = true
            manager.startUpdatingLocation()
            manager.startMonitoringSignificantLocationChanges()
        default:
            break
        }
    }

    nonisolated func locationManagerDidChangeAuthorization(_ manager: CLLocationManager) { Task { @MainActor in begin() } }
    nonisolated func locationManager(_ manager: CLLocationManager, didUpdateLocations locations: [CLLocation]) {}
    nonisolated func locationManager(_ manager: CLLocationManager, didFailWithError error: Error) {}
}
