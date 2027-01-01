import AVKit
import Combine
import UIKit

/// Plays videos and songs right here, in the player every iPhone app uses. Your place, captions and choices are the
/// same ones the website uses. What Apple's player can't open, such as MKV, AVI or WMV, is turned into something it can
/// while you watch (see Engine/reel).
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
    private var hdr = false // and says that it's HDR

    var lab: AVPlayer? { player }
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
        show(item)
        Presenter.top()?.present(controller, animated: true)
    }

    func closeIfPlaying(_ item: MediaItem) { if self.item?.id == item.id { close() } }

    // MARK: One video or song

    private func show(_ item: MediaItem) {
        save()
        self.item = item
        saved = Date()
        (converted, hdr) = (false, false)
        label.cues = []
        let file = Self.file(of: item)
        player?.replaceCurrentItem(with: nil)
        wait.startAnimating()
        Task {
            if await Self.opens(file) { await play(item, file) } else { await convert(item, file) }
        }

        watches = []
        captions = nil
        guard item.isVideo else { return }
        let captions = CaptionStore(item: item)
        self.captions = captions
        captions.$cues.combineLatest(captions.$size).receive(on: DispatchQueue.main).sink { [weak self] cues, size in
            MainActor.assumeIsolated {
                self?.label.scale = size
                self?.label.cues = cues
            }
        }.store(in: &watches)
        Task { await captions.load(search: true) }
    }

    private static func file(of item: MediaItem) -> URL {
        item.small > 0 ? Paths.small.appendingPathComponent(item.id + ".mp4") : Paths.media.appendingPathComponent(item.file)
    }

    /// Whether Apple's player can play all of a file by itself. Some MP4s have a picture or sound that it can't.
    private static func opens(_ file: URL) async -> Bool {
        guard ["mp4", "m4v", "mov", "3gp", "mp3", "m4a", "m4b", "aac", "wav", "flac", "aif", "aiff"].contains(file.pathExtension.lowercased()) else { return false }
        guard let tracks = try? await AVURLAsset(url: file).load(.tracks) else { return false }
        for track in tracks where track.mediaType == .video || track.mediaType == .audio {
            guard let (fine, formats) = try? await track.load(.isDecodable, .formatDescriptions), fine else { return false }
            // DTS and TrueHD in an MP4. iPhones stay silent, whatever they say.
            let silent = ["dtsc", "dtsh", "dtsl", "dtse", "dtsx", "mlpa"].map { $0.utf8.reduce(FourCharCode(0)) { $0 << 8 | FourCharCode($1) } }
            if formats.contains(where: { silent.contains($0.mediaSubType.rawValue) }) { return false }
        }
        return !tracks.isEmpty
    }

    private func convert(_ item: MediaItem, _ file: URL, hdr: Bool = AVPlayer.eligibleForHDRPlayback) async {
        do {
            let url = try await Engine.openReel(file, hdr: hdr)
            guard self.item?.id == item.id else {
                if !converted { Engine.closeReel() } // closed in the meantime
                return
            }
            converted = true
            self.hdr = hdr
            await play(item, url)
        } catch {
            guard self.item?.id == item.id else { return }
            close { Presenter.alert("Couldn't play it", error.localizedDescription) }
        }
    }

    private func play(_ item: MediaItem, _ url: URL) async {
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
        player.replaceCurrentItem(with: video)
        // The website may have got further since the library was read.
        let at = item.isVideo ? await LibraryStore.shared.position(in: item) : 0
        while video.status == .unknown, player.currentItem === video { try? await Task.sleep(nanoseconds: 30_000_000) }
        guard player.currentItem === video else { return }
        wait.stopAnimating()
        guard video.status == .readyToPlay else { return }
        if at > 0 { await video.seek(to: CMTime(seconds: at, preferredTimescale: 600), toleranceBefore: CMTime(seconds: 2, preferredTimescale: 600), toleranceAfter: .zero) }
        player.play()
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
            // Another chance: for a file that looked fine but isn't, or without the HDR label.
            if let item, !converted || hdr {
                let plain = converted, file = Self.file(of: item)
                (converted, hdr) = (true, false)
                player.replaceCurrentItem(with: nil)
                wait.startAnimating()
                Task { if plain { await convert(item, file, hdr: false) } else { await convert(item, file) } }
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
        if let ended { NotificationCenter.default.removeObserver(ended) }
        clock?.invalidate()
        player?.replaceCurrentItem(with: nil)
        wait.stopAnimating()
        wait.removeFromSuperview()
        label.removeFromSuperview()
        label.cues = []
        watches = []
        (self.controller, player, item, captions, clock, ears, ended, inPicture) = (nil, nil, nil, nil, nil, nil, nil, false)
        if converted { Engine.closeReel() }
        (converted, hdr) = (false, false)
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
