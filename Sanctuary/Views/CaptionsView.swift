import SwiftUI

/// Chooses captions for one video. The website shows the same ones.
struct CaptionsView: View {
    @StateObject private var captions: CaptionStore

    private let done: (() -> Void)?

    init(item: MediaItem, done: (() -> Void)? = nil) {
        _captions = StateObject(wrappedValue: CaptionStore(item: item))
        self.done = done
    }

    var body: some View {
        SheetPage(title: "Captions") {
            Text(captions.item.title).foregroundStyle(Theme.quiet)
            Card {
                Toggle(isOn: Binding(get: { captions.automatic }, set: { on in Task { await captions.setAutomatic(on) } })) {
                    Text("Automatic").font(.text(18, .semibold, .headline))
                    Text("Finds \(captions.languageName) captions for every video").foregroundStyle(Theme.quiet)
                }
            }
            Card {
                row("Off", nil, on: captions.chosen == nil) { await captions.choose(nil) }
                ForEach(captions.list) { caption in
                    Divider()
                    row(caption.label, note(caption), on: captions.chosen?.key == caption.key) { await captions.choose(caption) }
                }
            }
            if !captions.busy.isEmpty {
                HStack(spacing: 10) { ProgressView(); Text(captions.busy) }.foregroundStyle(Theme.quiet)
            }
            if !captions.problem.isEmpty { Text(captions.problem).foregroundStyle(Theme.warn) }
            if let online = captions.online {
                if !online.isEmpty {
                    Card {
                        Text("Online").font(.text(18, .semibold, .headline))
                        ForEach(online.prefix(30)) { found in
                            Divider()
                            row(found.release.isEmpty ? captions.languageName : found.release, found.exact ? "Made for this file" : nil, on: false) { await captions.use(found) }
                        }
                    }
                }
            } else if captions.busy.isEmpty {
                Button("Search online") { Task { await captions.lookUp() } }
                    .font(.text(17, .semibold)).foregroundStyle(Theme.accent).frame(minHeight: 44)
            }
        }
        .task { await captions.load(search: false) }
        .onDisappear { done?() }
    }

    private func note(_ caption: Caption) -> String? {
        switch caption.source {
        case "found": caption.name
        case "inside": "Inside the video"
        case "added": "Added from a file"
        default: "File next to the video"
        }
    }

    private func row(_ title: String, _ note: String?, on: Bool, _ action: @escaping () async -> Void) -> some View {
        Button { Task { await action() } } label: {
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.text(17, .semibold)).foregroundStyle(on ? Theme.accent : .white)
                    if let note, !note.isEmpty { Text(note).font(.text(14, .medium, .footnote)).foregroundStyle(Theme.quiet) }
                }
                Spacer(minLength: 0)
                if on { Image(systemName: "checkmark").foregroundStyle(Theme.accent) }
            }
            .frame(minHeight: 40)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}
