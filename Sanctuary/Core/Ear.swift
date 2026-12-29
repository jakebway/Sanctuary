import AVFoundation

/// Lets auto sync hear a movie. The Go half asks for a stretch of sound, and this decodes it (see Engine/ear.go).
enum Ear {
    static func lend() {
        SanctuarySetEar { path, start, length, job in
            guard let path else { return 0 }
            return Ear.play(URL(fileURLWithPath: String(cString: path)), from: start, length: length, job: job) ? 1 : 0
        }
    }

    /// Runs on a thread of the Go half, which waits for it.
    private static func play(_ file: URL, from start: Double, length: Double, job: Int32) -> Bool {
        let asset = AVURLAsset(url: file)
        guard let track = firstSoundTrack(of: asset), let reader = try? AVAssetReader(asset: asset) else { return false }
        let output = AVAssetReaderTrackOutput(track: track, outputSettings: [
            AVFormatIDKey: kAudioFormatLinearPCM, AVSampleRateKey: 8000, AVNumberOfChannelsKey: 1,
            AVLinearPCMBitDepthKey: 16, AVLinearPCMIsFloatKey: false, AVLinearPCMIsBigEndianKey: false, AVLinearPCMIsNonInterleaved: false,
        ])
        output.alwaysCopiesSampleData = false
        guard reader.canAdd(output) else { return false }
        reader.add(output)
        // Sound taken out of an MKV is played whole. Its length is only a guess, so asking for a stretch could fail.
        if !file.lastPathComponent.hasPrefix("sound-") {
            reader.timeRange = CMTimeRange(start: CMTime(seconds: start, preferredTimescale: 8000),
                                           duration: CMTime(seconds: length, preferredTimescale: 8000))
        }
        guard reader.startReading() else { return false }
        var more = true, heard = 0
        while more {
            autoreleasepool {
                guard let buffer = output.copyNextSampleBuffer() else { more = false; return }
                guard let block = CMSampleBufferGetDataBuffer(buffer) else { return }
                let size = CMBlockBufferGetDataLength(block)
                var samples = [Int16](repeating: 0, count: size / 2)
                guard size >= 2, CMBlockBufferCopyDataBytes(block, atOffset: 0, dataLength: samples.count * 2, destination: &samples) == noErr else { return }
                SanctuaryHear(job, &samples, Int32(samples.count))
                heard += samples.count
            }
        }
        return heard > 0 // even if it broke off, what was heard is useful
    }

    private static func firstSoundTrack(of asset: AVURLAsset) -> AVAssetTrack? {
        final class Box: @unchecked Sendable { var track: AVAssetTrack? }
        let box = Box(), done = DispatchSemaphore(value: 0)
        Task.detached {
            box.track = try? await asset.loadTracks(withMediaType: .audio).first
            done.signal()
        }
        done.wait()
        return box.track
    }
}
