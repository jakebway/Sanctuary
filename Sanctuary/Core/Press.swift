import CoreMedia
import VideoToolbox

/// Packs pictures for Apple's player with the iPhone's video chip. The Go half decodes old or unusual videos and hands
/// the frames over, a few seconds at a time (see Engine/reel/reel.h).
final class Press {
    static func lend() {
        var press = SanctuaryPress()
        press.open = { format, lane in
            guard let format, let lane, let press = Press(format.pointee, lane) else { return nil }
            return Unmanaged.passRetained(press).toOpaque()
        }
        press.frame = { press, y, yRow, uv, uvRow, time, fresh in
            guard let press, let y, let uv else { return 0 }
            return Unmanaged<Press>.fromOpaque(press).takeUnretainedValue().pack(y, Int(yRow), uv, Int(uvRow), time, fresh != 0) ? 1 : 0
        }
        press.finish = { press in
            guard let press else { return 0 }
            return Unmanaged<Press>.fromOpaque(press).takeUnretainedValue().finish() ? 1 : 0
        }
        press.close = { press in
            guard let press else { return }
            Unmanaged<Press>.fromOpaque(press).release()
        }
        withUnsafeMutablePointer(to: &press) { SanctuarySetPress($0) } // copied right away
    }

    private let session: VTCompressionSession, lane: UnsafeMutableRawPointer
    private let width: Int, height: Int, deep: Bool
    private let colors: [(CFString, CFString)]
    private let lock = NSLock()
    private var packed: [CMSampleBuffer] = [], failed = false
    private let room = DispatchSemaphore(value: 12) // frames on their way, so that they don't pile up in memory

    private init?(_ format: SanctuaryFormat, _ lane: UnsafeMutableRawPointer) {
        self.lane = lane
        (width, height, deep) = (Int(format.width), Int(format.height), format.deep != 0)
        let full = format.full != 0
        let kind = deep ? (full ? kCVPixelFormatType_420YpCbCr10BiPlanarFullRange : kCVPixelFormatType_420YpCbCr10BiPlanarVideoRange)
            : (full ? kCVPixelFormatType_420YpCbCr8BiPlanarFullRange : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange)
        let buffers: [CFString: Any] = [kCVPixelBufferPixelFormatTypeKey: kind, kCVPixelBufferWidthKey: width, kCVPixelBufferHeightKey: height,
                                        kCVPixelBufferIOSurfacePropertiesKey: [String: Any]()]
        var made: VTCompressionSession?
        VTCompressionSessionCreate(allocator: nil, width: format.width, height: format.height, codecType: kCMVideoCodecType_HEVC, encoderSpecification: nil,
                                   imageBufferAttributes: buffers as CFDictionary, compressedDataAllocator: nil, outputCallback: nil, refcon: nil,
                                   compressionSessionOut: &made)
        guard let made else { return nil }
        session = made

        // The numbers are from the H.273 standard. What the file doesn't say is guessed the way players do.
        let small = height < 720
        var colors: [(CFString, CFString)] = []
        switch format.primaries {
        case 9: colors.append((kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_ITU_R_2020))
        case 12: colors.append((kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_P3_D65))
        case 5: colors.append((kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_EBU_3213))
        case 6, 7: colors.append((kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_SMPTE_C))
        default: colors.append((kCVImageBufferColorPrimariesKey, kCVImageBufferColorPrimaries_ITU_R_709_2))
        }
        switch format.transfer {
        case 16: colors.append((kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_SMPTE_ST_2084_PQ))
        case 18: colors.append((kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_ITU_R_2100_HLG))
        default: colors.append((kCVImageBufferTransferFunctionKey, kCVImageBufferTransferFunction_ITU_R_709_2))
        }
        switch format.matrix {
        case 9, 10: colors.append((kCVImageBufferYCbCrMatrixKey, kCVImageBufferYCbCrMatrix_ITU_R_2020))
        case 1: colors.append((kCVImageBufferYCbCrMatrixKey, kCVImageBufferYCbCrMatrix_ITU_R_709_2))
        case 5, 6: colors.append((kCVImageBufferYCbCrMatrixKey, kCVImageBufferYCbCrMatrix_ITU_R_601_4))
        default: colors.append((kCVImageBufferYCbCrMatrixKey, small ? kCVImageBufferYCbCrMatrix_ITU_R_601_4 : kCVImageBufferYCbCrMatrix_ITU_R_709_2))
        }
        self.colors = colors

        // It only travels inside the iPhone, so it can be generous. Frames stay in order, which keeps jumping quick.
        let rate = max(4_000_000, Double(width * height) * min(format.fps, 60) * 0.2)
        set(kVTCompressionPropertyKey_ProfileLevel, deep ? kVTProfileLevel_HEVC_Main10_AutoLevel : kVTProfileLevel_HEVC_Main_AutoLevel)
        set(kVTCompressionPropertyKey_AllowFrameReordering, kCFBooleanFalse)
        set(kVTCompressionPropertyKey_PrioritizeEncodingSpeedOverQuality, kCFBooleanTrue)
        set(kVTCompressionPropertyKey_ExpectedFrameRate, format.fps as CFNumber)
        set(kVTCompressionPropertyKey_AverageBitRate, Int(rate) as CFNumber)
        set(kVTCompressionPropertyKey_MaxKeyFrameInterval, 100_000 as CFNumber)
        set(kVTCompressionPropertyKey_ColorPrimaries, colors[0].1)
        set(kVTCompressionPropertyKey_TransferFunction, colors[1].1)
        set(kVTCompressionPropertyKey_YCbCrMatrix, colors[2].1)
        #if targetEnvironment(simulator)
        set(kVTCompressionPropertyKey_RealTime, kCFBooleanTrue) // no video chip there, so quality comes second
        #endif
        guard VTCompressionSessionPrepareToEncodeFrames(session) == noErr else { return nil }
    }

    deinit { VTCompressionSessionInvalidate(session) }

    private func set(_ key: CFString, _ value: CFTypeRef?) { VTSessionSetProperty(session, key: key, value: value) }

    private func pack(_ y: UnsafePointer<UInt8>, _ yRow: Int, _ uv: UnsafePointer<UInt8>, _ uvRow: Int, _ time: Int64, _ fresh: Bool) -> Bool {
        autoreleasepool {
            var made: CVPixelBuffer?
            guard let pool = VTCompressionSessionGetPixelBufferPool(session), CVPixelBufferPoolCreatePixelBuffer(nil, pool, &made) == kCVReturnSuccess,
                  let picture = made, CVPixelBufferLockBaseAddress(picture, []) == kCVReturnSuccess else { return false }
            let bytes = width * (deep ? 2 : 1)
            for (plane, source, row, lines) in [(0, y, yRow, height), (1, uv, uvRow, height / 2)] {
                guard let target = CVPixelBufferGetBaseAddressOfPlane(picture, plane) else { continue }
                let step = CVPixelBufferGetBytesPerRowOfPlane(picture, plane)
                for line in 0..<lines { memcpy(target + line * step, source + line * row, bytes) }
            }
            CVPixelBufferUnlockBaseAddress(picture, [])
            for (key, value) in colors { CVBufferSetAttachment(picture, key, value, .shouldPropagate) }

            _ = room.wait(timeout: .now() + 2)
            let code = VTCompressionSessionEncodeFrame(session, imageBuffer: picture, presentationTimeStamp: CMTime(value: time, timescale: 90000), duration: .invalid,
                                                       frameProperties: fresh ? [kVTEncodeFrameOptionKey_ForceKeyFrame: true] as CFDictionary : nil,
                                                       infoFlagsOut: nil) { [weak self] status, _, frame in
                guard let self else { return }
                self.lock.withLock {
                    if status == noErr, let frame { self.packed.append(frame) } else { self.failed = true }
                }
                self.room.signal()
            }
            if code != noErr { room.signal() }
            return code == noErr
        }
    }

    /// Waits for the last frame, then hands them all over.
    private func finish() -> Bool {
        guard VTCompressionSessionCompleteFrames(session, untilPresentationTimeStamp: .invalid) == noErr else { return false }
        let (frames, bad) = lock.withLock { (packed, failed) }
        lock.withLock { (packed, failed) = ([], false) }
        guard !bad else { return false }
        for frame in frames {
            guard let block = CMSampleBufferGetDataBuffer(frame) else { return false }
            var data = Data(count: CMBlockBufferGetDataLength(block))
            let size = data.count
            guard size > 0, data.withUnsafeMutableBytes({ CMBlockBufferCopyDataBytes(block, atOffset: 0, dataLength: size, destination: $0.baseAddress!) }) == noErr else { return false }
            let notes = CMSampleBufferGetSampleAttachmentsArray(frame, createIfNecessary: false) as? [[CFString: Any]]
            let fresh = notes?.first?[kCMSampleAttachmentKey_NotSync] as? Bool != true
            var head = Data()
            if fresh, let about = CMSampleBufferGetFormatDescription(frame),
               let atoms = CMFormatDescriptionGetExtension(about, extensionKey: kCMFormatDescriptionExtension_SampleDescriptionExtensionAtoms) as? [String: Any] {
                head = atoms["hvcC"] as? Data ?? Data()
            }
            let time = CMTimeConvertScale(CMSampleBufferGetPresentationTimeStamp(frame), timescale: 90000, method: .default).value
            data.withUnsafeMutableBytes { bytes in
                head.withUnsafeMutableBytes { SanctuaryPressed(lane, bytes.baseAddress, Int32(size), time, fresh ? 1 : 0, $0.baseAddress, Int32($0.count)) }
            }
        }
        return true
    }
}
