import AVFoundation
setvbuf(stdout, nil, _IONBF, 0)
let source = URL(fileURLWithPath: CommandLine.arguments[1])
for (name, codec) in [("hevc", AVVideoCodecType.hevc), ("h264", .h264)] {
    let folder = URL(fileURLWithPath: "work-\(name)"), out = URL(fileURLWithPath: "out-\(name).mp4")
    do {
        let plan = try await Shrinker.plan(source)
        print(name, "plan", plan.size, plan.length.seconds, Int(plan.bits), "expected", plan.expected, "sounds", plan.sounds.count, "subtitles", plan.subtitles, plan.hasTVCaptions)
        // Stop it partway once, to see that it goes on where it was.
        let first = Shrinker(source: source, folder: folder, codec: codec, pieceLength: 20)
        let began = Date()
        do { try await first.run(plan, to: out) { if $0 > 0.5 { first.stop() } } ; print("not stopped?") } catch { print("stopped:", error, (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []) }
        let second = Shrinker(source: source, folder: folder, codec: codec, pieceLength: 20)
        try await second.run(plan, to: out) { _ in }
        print(name, "done in", Date().timeIntervalSince(began), "left behind:", FileManager.default.fileExists(atPath: folder.path))
        do { let again = try await Shrinker.plan(out); print("again?", again.bits) } catch { print("again:", error) }
        print("complete:", await Shrinker.isComplete(out, plan))
    } catch { print(name, "FAILED", error) }
}
