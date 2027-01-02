import AVKit
import Combine
import SwiftUI
import UIKit

/// Plays videos and songs right here, in the player every iPhone app uses. Your place, captions and choices are the
/// same ones the website uses. What Apple's player can't open, such as MKV, AVI or WMV, is turned into something it can
/// while you watch (see Engine/reel). Videos with captions go the same way, so that the captions are in the player's
/// own Subtitles menu.
@MainActor
final class Player: NSObject, AVPlayerViewControllerDelegate {
    static let shared = Player()

    private var controller: AVPlayerViewController?
    private var player: AVPlayer?
    private var item: MediaItem?
    private var captions: CaptionStore?
    private var clock: Timer?
    private var ears: Any? // tells the time to the captions
    private var watches: Set<AnyCancellable> = []
    private var ended: NSObjectProtocol?
    private var inPicture = false, saved = Date.distantPast
    private let label = CaptionLabel(), wait = UIActivityIndicatorView(style: .large)
    private var converted = false // this one goes through the Go half
    private var menu: [ReelCaption] = [], menuVersion = 0 // the captions that the player knows about
    private var picking: Task<Void, Never>?
    private var choosing: NSObjectProtocol?, route: NSObjectProtocol?
    private var onTV = false // over AirPlay
    private var layer: UIWindow? // the page with all captions, above the player
    private var plain = false // the captions' way didn't work for this one
    private var paused = false // stays that way after starting again
    private static let more = "Manage captions"

    var lab: AVPlayer? { player }
    func labDone() -> Bool { let was = layer != nil; closePage(); return was }
    func labStore() async -> CaptionStore? { guard let item else { return nil }; let other = CaptionStore(item: item); await other.prepare(); return other }
    var labChosen: String { captions?.chosen?.key ?? "off" }
    func labArrive() async { await captions?.load(search: false); await refresh() }
    static func labTitle(_ o: AVMediaSelectionOption) -> String? { title(o) }
    var isOpen: Bool { controller != nil }

    func open(_ item: MediaItem) {
        guard !isOpen else { return show(item) }
        let controller = AVPlayerViewController(), player = AVPlayer()
        controller.player = player
        controller.delegate = self
        controller.modalPresentationStyle = .fullScreen
        controller.canStartPictureInPictureAutomaticallyFromInline = true
        (self.controller, self.player) = (controller, player)

        // Real playback: other apps' music stops, the mute switch doesn't matter, and the lock screen shows what's on.
        let session = AVAudioSession.sharedInstance()
        try? session.setCategory(.playback, mode: item.isVideo ? .moviePlayback : .default)
        try? session.setActive(true)

        if let space = controller.contentOverlayView {
            label.translatesAutoresizingMaskIntoConstraints = false
            wait.translatesAutoresizingMaskIntoConstraints = false
            wait.color = .white
            space.addSubview(wait)
            space.addSubview(label)
            NSLayoutConstraint.activate([
                wait.centerXAnchor.constraint(equalTo: space.centerXAnchor),
                wait.centerYAnchor.constraint(equalTo: space.centerYAnchor),
                label.centerXAnchor.constraint(equalTo: space.centerXAnchor),
                label.widthAnchor.constraint(lessThanOrEqualTo: space.widthAnchor, multiplier: 0.86),
                label.bottomAnchor.constraint(equalTo: space.safeAreaLayoutGuide.bottomAnchor, constant: -26)
            ])
        }
        ears = player.addPeriodicTimeObserver(forInterval: CMTime(value: 1, timescale: 10), queue: .main) { [weak self] time in
            MainActor.assumeIsolated { self?.label.show(at: time.seconds) }
        }
        clock = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in MainActor.assumeIsolated { Player.shared.tick() } }
        onTV = Self.airPlays
        route = NotificationCenter.default.addObserver(forName: AVAudioSession.routeChangeNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { Player.shared.routeChanged() }
        }
        show(item)
        Presenter.top()?.present(controller, animated: true)
    }

    func closeIfPlaying(_ item: MediaItem) { if self.item?.id == item.id { close() } }

    // MARK: One video or song

    private func show(_ item: MediaItem) {
        save()
        self.item = item
        saved = Date()
        converted = false
        (menu, menuVersion, plain, paused) = ([], 0, false, false)
        label.cues = []
        player?.replaceCurrentItem(with: nil)
        wait.startAnimating()
        watches = []
        captions = nil
        guard item.isVideo else { Task { await start(item) }; return }
        let captions = CaptionStore(item: item)
        self.captions = captions
        captions.$cues.combineLatest(captions.$size).receive(on: DispatchQueue.main).sink { [weak self] cues, size in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.label.scale = size
                self.label.cues = self.menu.isEmpty ? cues : []
            }
        }.store(in: &watches)
        Task {
            await captions.prepare()
            await start(item)
            await captions.load(search: true) // may find some, or correct their timing
            await refresh()
        }
    }

    /// Plays the file itself if that's possible, which is the quickest and works with AirPlay, or else by way of the Go half.
    private func start(_ item: MediaItem, at: Double? = nil) async {
        let file = Self.file(of: item)
        let (opens, turned) = await Self.opens(file)
        guard self.item?.id == item.id else { return }
        var list: [ReelCaption] = []
        // Once the menu is there it stays, even when its last captions are deleted.
        if let captions, !captions.list.isEmpty || !menu.isEmpty, !(opens && (turned || onTV || plain)) {
            var names: Set<String> = [Self.more]
            for caption in captions.list {
                // The menu shows the language if it knows it, so only the first ones in each language tell it.
                let language = Language.plain(caption.lang), first = !language.isEmpty && names.insert(Language.name(language)).inserted
                var name = first ? Language.name(language) : caption.label, n = 2
                while !first, !names.insert(name).inserted { name = "\(caption.label) \(n)"; n += 1 }
                list.append(ReelCaption(key: caption.key, name: name, language: first ? language : "", chosen: captions.chosen?.key == caption.key,
                                        apart: !first, shift: captions.shift(of: caption)))
            }
            list.append(ReelCaption(key: "", name: Self.more, language: "", chosen: false, apart: true, shift: 0))
        }
        let words = list.isEmpty // then the player can't show them, so this does
        if let captions, captions.wantsWords != words {
            captions.wantsWords = words
            if words { Task { await captions.choose(captions.chosen, remember: false) } }
        }
        if !words { label.cues = [] }
        (menu, menuVersion) = (list, captions?.version ?? 0)
        if opens, list.isEmpty {
            if converted { converted = false; Engine.closeReel() }
            await play(item, file, at: at)
        } else { await convert(item, file, at: at) }
    }

    /// Starts again at the same place if there's something new for the menu.
    private func refresh() async {
        guard let item, let captions, let player, captions.version != menuVersion || captions.chosen?.key != menu.first(where: \.chosen)?.key, !onTV, !plain else { return }
        if captions.version == menuVersion, !menu.isEmpty { return await select() }
        await restart(item, player)
    }

    private func restart(_ item: MediaItem, _ player: AVPlayer, fromPage: Bool = false) async {
        let at = player.currentItem?.status == .readyToPlay ? player.currentTime().seconds : nil
        paused = at != nil && player.timeControlStatus == .paused && !fromPage
        await start(item, at: at)
    }

    // MARK: The player's Subtitles menu

    private static func title(_ option: AVMediaSelectionOption) -> String? {
        AVMetadataItem.metadataItems(from: option.commonMetadata, filteredByIdentifier: .commonIdentifierTitle).first?.stringValue
    }

    /// Ticks the captions that are chosen.
    private func select() async {
        guard !menu.isEmpty, let video = player?.currentItem, let group = try? await video.asset.loadMediaSelectionGroup(for: .legible) else { return }
        let name = menu.first { $0.key == captions?.chosen?.key }?.name
        video.select(name.flatMap { name in group.options.first { Self.title($0) == name || $0.displayName == name } }, in: group)
    }

    private func noticePick(_ video: AVPlayerItem) {
        picking?.cancel()
        picking = Task { await picked(video) }
    }

    /// Something was picked in the player. It counts for the website too.
    private func picked(_ video: AVPlayerItem) async {
        guard !menu.isEmpty, player?.currentItem === video, video.status == .readyToPlay, let captions,
              let group = try? await video.asset.loadMediaSelectionGroup(for: .legible) else { return }
        guard let option = video.currentMediaSelection.selectedMediaOption(in: group) else {
            // The menu can turn them off for a moment on the way to another line, which isn't a choice.
            try? await Task.sleep(nanoseconds: 500_000_000)
            guard !Task.isCancelled, player?.currentItem === video, video.currentMediaSelection.selectedMediaOption(in: group) == nil else { return }
            if captions.chosen != nil { await captions.choose(nil) }
            return
        }
        guard let line = menu.first(where: { $0.name == Self.title(option) }) ?? menu.first(where: { $0.name == option.displayName }) else { return } // one of Apple's
        if line.key.isEmpty {
            await select() // that one only opens the list
            return browse()
        }
        if captions.chosen?.key != line.key, let caption = captions.list.first(where: { $0.key == line.key }) { await captions.choose(caption) }
    }

    /// The same page as in the library, on top of the player.
    private func browse() {
        guard let item, layer == nil, let scene = controller?.view.window?.windowScene else { return }
        player?.pause()
        let layer = UIWindow(windowScene: scene)
        layer.windowLevel = .normal + 1
        layer.overrideUserInterfaceStyle = .dark
        layer.rootViewController = UIHostingController(rootView: CaptionsView(item: item).tint(Theme.accent).environment(\.closePage) { Player.shared.closePage() })
        layer.alpha = 0
        layer.isHidden = false
        UIView.animate(withDuration: 0.25) { layer.alpha = 1 }
        self.layer = layer
    }

    private func closePage() {
        layer?.isHidden = true
        layer = nil
        guard let item, let player, let captions else { return }
        Task {
            let before = captions.chosen
            await captions.prepare()
            guard self.item?.id == item.id else { return }
            if captions.chosen != before || captions.list.map(\.key) != menu.map(\.key).filter({ !$0.isEmpty }) { await restart(item, player, fromPage: true) } else { player.play() }
        }
    }

    // MARK: AirPlay

    private static var airPlays: Bool { AVAudioSession.sharedInstance().currentRoute.outputs.contains { $0.portType == .airPlay } }

    /// An Apple TV can't reach an address inside this iPhone, so it gets the file itself where that's possible.
    private func routeChanged() {
        let now = Self.airPlays
        guard now != onTV else { return }
        onTV = now
        guard let item, let player, item.isVideo, captions?.list.isEmpty == false else { return }
        Task { if await Self.opens(Self.file(of: item)).0 { await restart(item, player) } }
    }

    private static func file(of item: MediaItem) -> URL {
        item.small > 0 ? Paths.small.appendingPathComponent(item.id + ".mp4") : Paths.media.appendingPathComponent(item.file)
    }

    /// Whether Apple's player can play all of a file by itself, and whether it lies on its side, like a video from the
    /// camera. Some MP4s have a picture or sound that it can't play.
    private static func opens(_ file: URL) async -> (Bool, turned: Bool) {
        guard ["mp4", "m4v", "mov", "3gp", "mp3", "m4a", "m4b", "aac", "wav", "flac", "aif", "aiff"].contains(file.pathExtension.lowercased()) else { return (false, false) }
        guard let tracks = try? await AVURLAsset(url: file).load(.tracks) else { return (false, false) }
        for track in tracks where track.mediaType == .video || track.mediaType == .audio {
            guard let (fine, formats) = try? await track.load(.isDecodable, .formatDescriptions), fine else { return (false, false) }
            // DTS and TrueHD in an MP4. iPhones stay silent, whatever they say.
            let silent = ["dtsc", "dtsh", "dtsl", "dtse", "dtsx", "mlpa"].map { $0.utf8.reduce(FourCharCode(0)) { $0 << 8 | FourCharCode($1) } }
            if formats.contains(where: { silent.contains($0.mediaSubType.rawValue) }) { return (false, false) }
        }
        let turned = (try? await tracks.first { $0.mediaType == .video }?.load(.preferredTransform)).map { $0.b != 0 || $0.a < 0 } ?? false
        // A video without sound may have one that Apple's player doesn't even list.
        return (tracks.contains { $0.mediaType == .audio }, turned)
    }

    private func convert(_ item: MediaItem, _ file: URL, at: Double? = nil) async {
        do {
            let url = try await Engine.openReel(file, id: item.id, captions: menu)
            guard self.item?.id == item.id else {
                if !converted { Engine.closeReel() } // closed in the meantime
                return
            }
            converted = true
            await play(item, url, at: at)
        } catch {
            guard self.item?.id == item.id else { return }
            close { Presenter.alert("Couldn't play it", error.localizedDescription) }
        }
    }

    private func play(_ item: MediaItem, _ url: URL, at place: Double?) async {
        guard let player, self.item?.id == item.id else { return }
        let video = AVPlayerItem(url: url)
        video.externalMetadata = [text(.commonIdentifierTitle, item.title)]
        if item.art, let art = try? Data(contentsOf: Paths.art.appendingPathComponent(item.id + ".jpg")) {
            let picture = AVMutableMetadataItem()
            picture.identifier = .commonIdentifierArtwork
            picture.value = art as NSData
            picture.dataType = kCMMetadataBaseDataType_JPEG as String
            picture.extendedLanguageTag = "und"
            video.externalMetadata.append(picture)
        }
        if !url.isFileURL { video.preferredForwardBufferDuration = 30 } // no need to convert far ahead
        player.allowsExternalPlayback = url.isFileURL // an Apple TV can't reach an address inside this iPhone
        if let ended { NotificationCenter.default.removeObserver(ended) }
        ended = NotificationCenter.default.addObserver(forName: AVPlayerItem.didPlayToEndTimeNotification, object: video, queue: .main) { _ in
            MainActor.assumeIsolated { Player.shared.finished() }
        }
        if let choosing { NotificationCenter.default.removeObserver(choosing) }
        choosing = nil
        player.appliesMediaSelectionCriteriaAutomatically = menu.isEmpty // otherwise Sanctuary knows what was chosen
        player.replaceCurrentItem(with: video)
        // The website may have got further since the library was read.
        let at = place != nil ? place! : item.isVideo ? await LibraryStore.shared.position(in: item) : 0
        while video.status == .unknown, player.currentItem === video { try? await Task.sleep(nanoseconds: 30_000_000) }
        guard player.currentItem === video else { return }
        wait.stopAnimating()
        guard video.status == .readyToPlay else { return }
        if at > 0 { await video.seek(to: CMTime(seconds: at, preferredTimescale: 600), toleranceBefore: CMTime(seconds: 2, preferredTimescale: 600), toleranceAfter: .zero) }
        await select()
        guard player.currentItem === video else { return }
        choosing = NotificationCenter.default.addObserver(forName: AVPlayerItem.mediaSelectionDidChangeNotification, object: video, queue: .main) { _ in
            MainActor.assumeIsolated { Player.shared.noticePick(video) }
        }
        if !paused { player.play() }
        paused = false
    }

    private func text(_ kind: AVMetadataIdentifier, _ value: String) -> AVMetadataItem {
        let item = AVMutableMetadataItem()
        item.identifier = kind
        item.value = value as NSString
        item.extendedLanguageTag = "und"
        return item
    }

    private func finished() {
        save()
        let songs = LibraryStore.shared.items.filter { !$0.isVideo }
        if let item, let now = songs.firstIndex(where: { $0.id == item.id }), now + 1 < songs.count { return show(songs[now + 1]) }
        close()
    }

    private func tick() {
        guard let controller, let player else { return }
        if let video = player.currentItem, video.status == .failed {
            let reason = video.error?.localizedDescription ?? ""
            // A file that looked fine but isn't gets a second chance.
            if let item, !converted {
                converted = true
                player.replaceCurrentItem(with: nil)
                wait.startAnimating()
                Task { await convert(item, Self.file(of: item)) }
                return
            }
            if let item, !menu.isEmpty, !plain {
                plain = true
                player.replaceCurrentItem(with: nil)
                wait.startAnimating()
                Task { await start(item) }
                return
            }
            close { Presenter.alert("Couldn't play it", reason) }
            return
        }
        // Closed with its own button or a swipe. A picture in picture has no window either, but isn't over.
        if !inPicture, controller.presentingViewController == nil, !controller.isBeingPresented { return close() }
        if player.timeControlStatus == .playing, Date().timeIntervalSince(saved) > 10 { save() }
    }

    /// Remembers how far you got, for here and the website.
    private func save() {
        saved = Date()
        guard let item, item.isVideo, let video = player?.currentItem, video.status == .readyToPlay else { return }
        let at = video.currentTime().seconds, length = video.duration.seconds
        guard at.isFinite, length.isFinite, length > 0 else { return }
        Task { _ = try? await Engine.ask("POST", "/api/position/\(item.id)", "{\"at\":\(at),\"duration\":\(length)}") }
    }

    private func close(then: (() -> Void)? = nil) {
        guard let controller else { return }
        save()
        player?.pause()
        if let ears { player?.removeTimeObserver(ears) }
        for watch in [ended, choosing, route] { if let watch { NotificationCenter.default.removeObserver(watch) } }
        layer?.isHidden = true
        (choosing, route, menu, layer) = (nil, nil, [], nil)
        clock?.invalidate()
        player?.replaceCurrentItem(with: nil)
        wait.stopAnimating()
        wait.removeFromSuperview()
        label.removeFromSuperview()
        label.cues = []
        watches = []
        (self.controller, player, item, captions, clock, ears, ended, inPicture) = (nil, nil, nil, nil, nil, nil, nil, false)
        if converted { Engine.closeReel() }
        converted = false
        // Back to the quiet mode that keeps the server running, or let go of the sound if it's off.
        ServerController.shared.soundIsFree()
        if controller.presentingViewController != nil { controller.dismiss(animated: true) { then?() } } else { then?() }
        Task {
            try? await Task.sleep(nanoseconds: 400_000_000) // the position is being saved
            LibraryStore.shared.reload()
        }
    }

    // MARK: Picture in picture

    func playerViewControllerWillStartPictureInPicture(_ playerViewController: AVPlayerViewController) { inPicture = true }
    func playerViewController(_ playerViewController: AVPlayerViewController, failedToStartPictureInPictureWithError error: Error) { inPicture = false }
    func playerViewControllerDidStopPictureInPicture(_ playerViewController: AVPlayerViewController) { inPicture = false }

    func playerViewController(_ playerViewController: AVPlayerViewController,
                              restoreUserInterfaceForPictureInPictureStopWithCompletionHandler done: @escaping (Bool) -> Void) {
        guard playerViewController.presentingViewController == nil, let top = Presenter.top() else { return done(true) }
        top.present(playerViewController, animated: true) { done(true) }
    }
}

/// The captions on top of the picture.
private final class CaptionLabel: UILabel {
    var cues: [Cue] = [] { didSet { shown = nil; attributedText = nil } }
    var scale = 1.0 { didSet { shown = nil } }
    private var shown: [Cue]?

    init() {
        super.init(frame: .zero)
        numberOfLines = 0
        textAlignment = .center
        isUserInteractionEnabled = false
        layer.shadowColor = UIColor.black.cgColor
        layer.shadowOpacity = 1
        layer.shadowRadius = 3
        layer.shadowOffset = CGSize(width: 0, height: 1)
    }

    required init?(coder: NSCoder) { fatalError("not used") }

    func show(at time: Double) {
        let now = cues.filter { $0.start <= time && time < $0.end }
        guard now != shown else { return }
        shown = now
        let width = superview?.bounds.width ?? 400, size = max(17, min(34, width * 0.03)) * scale
        let font = UIFont(name: "Figtree-SemiBold", size: size) ?? .systemFont(ofSize: size, weight: .semibold)
        let whole = NSMutableAttributedString()
        for cue in now {
            if whole.length > 0 { whole.append(NSAttributedString(string: "\n")) }
            whole.append(NSAttributedString(string: cue.text, attributes: [
                .font: font, .foregroundColor: UIColor.white, .strokeColor: UIColor.black, .strokeWidth: -2.5, .obliqueness: cue.italic ? 0.18 : 0
            ]))
        }
        attributedText = whole
    }
}
