import AVFoundation

/// Makes a video much smaller without a visible difference: HEVC, which needs about half the data of the H.264 most
/// films come in. The size of the picture stays the same.
///
/// It works in pieces of a few minutes that stay on disk, so when iOS interrupts it, only one piece is lost.
/// Nothing in here depends on the rest of the app.
final class Shrinker: @unchecked Sendable {
    enum Trouble: Error { case notWorthIt, unreadable, stopped, wentWrong(String) }

    private let source: URL, folder: URL
    private let codec: AVVideoCodecType, pieceLength: Double
    private let lock = NSLock()
    private var isStopped = false

    /// folder keeps the pieces between attempts.
    init(source: URL, folder: URL, codec: AVVideoCodecType = .hevc, pieceLength: Double = 240) {
        self.source = source
        self.folder = folder
        self.codec = codec
        self.pieceLength = pieceLength
    }

    func stop() { lock.withLock { isStopped = true } }
    private var stopped: Bool { lock.withLock { isStopped } }

    /// What to make of a video, or why not to.
    struct Plan {
        let track: AVAssetTrack, sounds: [AVAssetTrack] // the main one first
        let length: CMTime, size: CGSize, transform: CGAffineTransform, frameRate: Float, timescale: CMTimeScale
        let format: CMFormatDescription
        let bits: Double // per second, picture only
        var expected: Int64 { Int64((bits + 200_000 * Double(sounds.count)) * length.seconds / 8) }
        /// Subtitles inside the file. The lighter version won't have them, so they have to be saved elsewhere.
        let subtitles: Int
        /// Old TV captions, which can't be saved.
        let hasTVCaptions: Bool
    }

    static func plan(_ source: URL) async throws -> Plan {
        let asset = AVURLAsset(url: source)
        guard let tracks = try? await asset.loadTracks(withMediaType: .video), let track = tracks.first,
              let (range, size, transform) = try? await track.load(.timeRange, .naturalSize, .preferredTransform),
              let (rate, bits, timescale) = try? await track.load(.nominalFrameRate, .estimatedDataRate, .naturalTimeScale),
              let format = try? await track.load(.formatDescriptions).first,
              range.end.isNumeric, range.end.seconds > 1, size.width > 0 else { throw Trouble.unreadable }
        // Already in a modern format, which this could only make worse.
        let modern: Set<FourCharCode> = [kCMVideoCodecType_HEVC, kCMVideoCodecType_HEVCWithAlpha, kCMVideoCodecType_DolbyVisionHEVC,
                                         kCMVideoCodecType_AV1, kCMVideoCodecType_VP9]
        guard !modern.contains(CMFormatDescriptionGetMediaSubType(format)) else { throw Trouble.notWorthIt }
        let pixels = Double(size.width * size.height), frames = Double(min(max(rate, 10), 60))
        // 1080p film: about 4 megabits a second. Bigger pictures need less for each pixel, more frames less for each frame.
        let share = pixels > 3_000_000 ? 0.05 : pixels > 1_000_000 ? 0.08 : 0.1
        let ideal = share * pixels * (frames <= 30 ? frames : 30 + (frames - 30) / 2)
        // A video that's this light already has lost detail before. Another round would show.
        guard Double(bits) > ideal * 1.1 else { throw Trouble.notWorthIt }
        var sounds = try await asset.loadTracks(withMediaType: .audio)
        for (i, sound) in sounds.enumerated() where (try? await sound.load(.isEnabled)) == true {
            sounds.insert(sounds.remove(at: i), at: 0)
            break
        }
        let subtitles = try await asset.loadTracks(withMediaType: .subtitle).count
        let tv = try await asset.loadTracks(withMediaType: .closedCaption).count
        return Plan(track: track, sounds: sounds, length: range.end, size: size, transform: transform, frameRate: rate,
                    timescale: timescale, format: format, bits: min(ideal, Double(bits) * 0.65), subtitles: subtitles, hasTVCaptions: tv > 0)
    }

    /// Makes the smaller file. Can be called again after an interruption to go on where it was.
    func run(_ plan: Plan, to target: URL, progress: @escaping @Sendable (Double) -> Void) async throws {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let count = Int((plan.length.seconds / pieceLength).rounded(.up))
        var pieces: [(file: URL, start: CMTime)] = []
        for number in 0..<count {
            let start = CMTime(seconds: Double(number) * pieceLength, preferredTimescale: 600)
            let end = number == count - 1 ? plan.length + CMTime(value: 1, timescale: 1) : CMTime(seconds: Double(number + 1) * pieceLength, preferredTimescale: 600)
            let file = folder.appendingPathComponent("piece-\(number).mov")
            if !FileManager.default.fileExists(atPath: file.path) {
                let draft = folder.appendingPathComponent("draft.mov")
                try? FileManager.default.removeItem(at: draft)
                let any = try await makePiece(plan, from: start, to: end, file: draft) { seconds in
                    progress(0.97 * min(1, seconds / plan.length.seconds))
                }
                // Nothing in the last bit of the film: remember that with an empty file.
                if any { try FileManager.default.moveItem(at: draft, to: file) } else { try Data().write(to: file) }
            }
            let bytes = (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
            if bytes > 0 { pieces.append((file, start)) }
            progress(0.97 * Double(number + 1) / Double(count))
        }
        let draft = folder.appendingPathComponent("whole.mp4")
        try? FileManager.default.removeItem(at: draft)
        try await join(plan, pieces, to: draft)
        guard await Self.isComplete(draft, plan) else { throw Trouble.wentWrong("Something is missing.") }
        let old = (try? source.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
        let new = (try? draft.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
        guard new > 0, Double(new) < Double(old) * 0.85 else {
            try? FileManager.default.removeItem(at: folder)
            throw Trouble.notWorthIt
        }
        try? FileManager.default.removeItem(at: target)
        try FileManager.default.moveItem(at: draft, to: target)
        try? FileManager.default.removeItem(at: folder)
    }

    /// Whether all of the picture and every language made it into the lighter version.
    static func isComplete(_ file: URL, _ plan: Plan) async -> Bool {
        let made = AVURLAsset(url: file)
        guard let picture = try? await made.loadTracks(withMediaType: .video).first?.load(.timeRange),
              abs(picture.end.seconds - plan.length.seconds) < 1.5,
              let sounds = try? await made.loadTracks(withMediaType: .audio), sounds.count == plan.sounds.count else { return false }
        for (before, after) in zip(plan.sounds, sounds) {
            guard let old = try? await before.load(.timeRange), let new = try? await after.load(.timeRange),
                  abs(old.end.seconds - new.end.seconds) < 1.5 else { return false }
        }
        return true
    }

    // MARK: Pieces

    /// The picture from start up to end. False if there are no frames in there.
    private func makePiece(_ plan: Plan, from start: CMTime, to end: CMTime, file: URL, done: @escaping @Sendable (Double) -> Void) async throws -> Bool {
        let asset = AVURLAsset(url: source)
        guard let track = try await asset.loadTracks(withMediaType: .video).first(where: { $0.trackID == plan.track.trackID }) else { throw Trouble.unreadable }
        let reader = try AVAssetReader(asset: asset)
        // Begins a second early: iOS moves the first frame it gives to the start of the range, and that one has to be
        // among those that get dropped below.
        reader.timeRange = CMTimeRange(start: max(.zero, start - CMTime(value: 1, timescale: 1)), end: end)
        let output = AVAssetReaderTrackOutput(track: track, outputSettings: [
            kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        ])
        output.alwaysCopiesSampleData = false
        guard reader.canAdd(output) else { throw Trouble.unreadable }
        reader.add(output)

        var settings: [String: Any] = [
            AVVideoCodecKey: codec, AVVideoWidthKey: Int(plan.size.width), AVVideoHeightKey: Int(plan.size.height),
            AVVideoCompressionPropertiesKey: [
                AVVideoAverageBitRateKey: Int(plan.bits), AVVideoMaxKeyFrameIntervalDurationKey: 4,
                AVVideoAllowFrameReorderingKey: true, AVVideoExpectedSourceFrameRateKey: Int(max(1, plan.frameRate.rounded()))
            ] as [String: Any]
        ]
        let about = CMFormatDescriptionGetExtensions(plan.format) as? [String: Any] ?? [:]
        if let primaries = about[kCMFormatDescriptionExtension_ColorPrimaries as String],
           let transfer = about[kCMFormatDescriptionExtension_TransferFunction as String],
           let matrix = about[kCMFormatDescriptionExtension_YCbCrMatrix as String] {
            settings[AVVideoColorPropertiesKey] = [AVVideoColorPrimariesKey: primaries, AVVideoTransferFunctionKey: transfer, AVVideoYCbCrMatrixKey: matrix]
        }
        let writer = try AVAssetWriter(outputURL: file, fileType: .mov)
        guard writer.canApply(outputSettings: settings, forMediaType: .video) else { throw Trouble.wentWrong("This iPhone can't make HEVC like this.") }
        let input = AVAssetWriterInput(mediaType: .video, outputSettings: settings)
        input.expectsMediaDataInRealTime = false
        input.mediaTimeScale = plan.timescale
        writer.add(input)

        guard reader.startReading() else { throw reader.error ?? Trouble.unreadable }
        guard writer.startWriting() else { throw writer.error ?? Trouble.wentWrong("Couldn't start.") }
        writer.startSession(atSourceTime: start)
        var frames = 0
        await feed(input) { [self] in
            while !stopped, let sample = output.copyNextSampleBuffer() {
                let time = CMSampleBufferGetPresentationTimeStamp(sample)
                guard CMSampleBufferGetNumSamples(sample) > 0, time >= start, time < end else { continue } // belongs to the piece next to it
                frames += 1
                if frames % 48 == 0 { done(time.seconds) }
                return sample
            }
            return nil
        }
        return try await finish(writer, [reader]) { frames > 0 }
    }

    // MARK: Putting them together

    /// Puts the pieces one after another without touching the picture again, and adds the sound.
    private func join(_ plan: Plan, _ pieces: [(file: URL, start: CMTime)], to file: URL) async throws {
        guard let first = pieces.first,
              let format = try await AVURLAsset(url: first.file).loadTracks(withMediaType: .video).first?.load(.formatDescriptions).first else { throw Trouble.unreadable }
        let writer = try AVAssetWriter(outputURL: file, fileType: .mp4)
        writer.shouldOptimizeForNetworkUse = true
        let picture = AVAssetWriterInput(mediaType: .video, outputSettings: nil, sourceFormatHint: format)
        picture.expectsMediaDataInRealTime = false
        picture.transform = plan.transform
        picture.mediaTimeScale = plan.timescale
        writer.add(picture)

        var sounds: [(reader: AVAssetReader, output: AVAssetReaderTrackOutput, input: AVAssetWriterInput)] = []
        let film = AVURLAsset(url: source), tracks = try await film.loadTracks(withMediaType: .audio)
        for wanted in plan.sounds {
            guard let track = tracks.first(where: { $0.trackID == wanted.trackID }) else { throw Trouble.unreadable }
            let form = try await track.load(.formatDescriptions).first, bits = try await track.load(.estimatedDataRate)
            let keep = form.map { CMFormatDescriptionGetMediaSubType($0) == kAudioFormatMPEG4AAC } == true && bits < 260_000
            let reader = try AVAssetReader(asset: film)
            let output = AVAssetReaderTrackOutput(track: track, outputSettings: keep ? nil : [
                AVFormatIDKey: kAudioFormatLinearPCM, AVSampleRateKey: 48000, AVNumberOfChannelsKey: 2,
                AVLinearPCMBitDepthKey: 16, AVLinearPCMIsFloatKey: false, AVLinearPCMIsBigEndianKey: false, AVLinearPCMIsNonInterleaved: false
            ])
            output.alwaysCopiesSampleData = false
            guard reader.canAdd(output) else { throw Trouble.unreadable }
            reader.add(output)
            let input = AVAssetWriterInput(mediaType: .audio, outputSettings: keep ? nil : [
                AVFormatIDKey: kAudioFormatMPEG4AAC, AVSampleRateKey: 48000, AVNumberOfChannelsKey: 2, AVEncoderBitRateKey: 192_000
            ], sourceFormatHint: keep ? form : nil)
            input.expectsMediaDataInRealTime = false
            input.marksOutputTrackAsEnabled = sounds.isEmpty
            input.languageCode = try await track.load(.languageCode)
            input.extendedLanguageTag = try await track.load(.extendedLanguageTag)
            writer.add(input)
            sounds.append((reader, output, input))
        }
        if sounds.count > 1 { // they're versions of the same thing, so players should offer a choice
            let group = AVAssetWriterInputGroup(inputs: sounds.map(\.input), defaultInput: sounds[0].input)
            if writer.canAdd(group) { writer.add(group) }
        }
        for sound in sounds { guard sound.reader.startReading() else { throw sound.reader.error ?? Trouble.unreadable } }
        guard writer.startWriting() else { throw writer.error ?? Trouble.wentWrong("Couldn't start.") }
        writer.startSession(atSourceTime: .zero)

        var readers: [AVAssetReader] = []
        for piece in pieces { // opened beforehand, so nothing has to wait while writing
            let asset = AVURLAsset(url: piece.file)
            guard let track = try await asset.loadTracks(withMediaType: .video).first else { throw Trouble.unreadable }
            let reader = try AVAssetReader(asset: asset)
            let output = AVAssetReaderTrackOutput(track: track, outputSettings: nil)
            output.alwaysCopiesSampleData = false
            reader.add(output)
            readers.append(reader)
        }
        var number = 0, broken = false
        async let pictures: Void = feed(picture) { [self] in
            while !stopped, !broken, number < pieces.count {
                let reader = readers[number]
                if reader.status == .unknown, !reader.startReading() { broken = true; return nil }
                guard let sample = reader.outputs[0].copyNextSampleBuffer() else {
                    if reader.status != .completed { broken = true }
                    number += 1
                    continue
                }
                guard CMSampleBufferGetNumSamples(sample) > 0, CMSampleBufferGetDataBuffer(sample) != nil else { continue }
                guard let moved = Self.move(sample, by: pieces[number].start) else { broken = true; return nil }
                return moved
            }
            return nil
        }
        await withTaskGroup(of: Void.self) { group in // all at once, because the writer mixes them together
            for sound in sounds {
                group.addTask { [self] in await feed(sound.input) { [self] in stopped ? nil : sound.output.copyNextSampleBuffer() } }
            }
        }
        await pictures
        _ = try await finish(writer, readers + sounds.map(\.reader)) { !broken }
        if broken { throw Trouble.wentWrong("A piece couldn't be read.") }
    }

    private static func move(_ sample: CMSampleBuffer, by offset: CMTime) -> CMSampleBuffer? {
        var count = 0
        CMSampleBufferGetSampleTimingInfoArray(sample, entryCount: 0, arrayToFill: nil, entriesNeededOut: &count)
        var times = [CMSampleTimingInfo](repeating: CMSampleTimingInfo(), count: count)
        guard CMSampleBufferGetSampleTimingInfoArray(sample, entryCount: count, arrayToFill: &times, entriesNeededOut: nil) == noErr else { return nil }
        for i in times.indices {
            times[i].presentationTimeStamp = times[i].presentationTimeStamp + offset
            if times[i].decodeTimeStamp.isValid { times[i].decodeTimeStamp = times[i].decodeTimeStamp + offset }
        }
        var moved: CMSampleBuffer?
        CMSampleBufferCreateCopyWithNewTiming(allocator: nil, sampleBuffer: sample, sampleTimingEntryCount: count, sampleTimingArray: &times, sampleBufferOut: &moved)
        return moved
    }

    // MARK: Helpers

    /// Gives the writer one sample after another until there are none left.
    private func feed(_ input: AVAssetWriterInput, next: @escaping () -> CMSampleBuffer?) async {
        await withCheckedContinuation { (finished: CheckedContinuation<Void, Never>) in
            let queue = DispatchQueue(label: "shrinker", qos: .utility)
            var over = false
            input.requestMediaDataWhenReady(on: queue) {
                while !over, input.isReadyForMoreMediaData {
                    if let sample = next(), input.append(sample) { continue }
                    over = true
                    input.markAsFinished()
                    finished.resume()
                }
            }
        }
    }

    private func finish(_ writer: AVAssetWriter, _ readers: [AVAssetReader], any: () -> Bool) async throws -> Bool {
        if stopped { readers.forEach { $0.cancelReading() }; writer.cancelWriting(); throw Trouble.stopped }
        if let failed = readers.first(where: { $0.status == .failed }) { writer.cancelWriting(); throw failed.error ?? Trouble.unreadable }
        if writer.status == .failed { throw writer.error ?? Trouble.wentWrong("Couldn't write.") }
        guard any() else { writer.cancelWriting(); return false }
        await writer.finishWriting()
        guard writer.status == .completed else { throw writer.error ?? Trouble.wentWrong("Couldn't finish.") }
        return true
    }
}
