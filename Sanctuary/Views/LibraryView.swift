import SwiftUI

struct LibraryView: View {
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var maker: SmallCopyMaker
    @State private var doomed: MediaItem?
    @State private var naming: MediaItem?
    @State private var name = ""

    var body: some View {
        Text("Your library").font(.title2.bold()).padding(.top, 8)
        Menu {
            Button { library.pickFiles() } label: { Label("From Files", systemImage: "folder") }
            Button { library.pickPhotos() } label: { Label("Videos from Photos", systemImage: "photo.on.rectangle") }
        } label: {
            Label(library.adding ? "Adding..." : "Add movies or music", systemImage: "plus")
                .font(.headline)
                .frame(maxWidth: .infinity, minHeight: 50)
                .background(Theme.accent.opacity(0.2), in: RoundedRectangle(cornerRadius: 15, style: .continuous))
        }
        .disabled(library.adding)

        if library.items.isEmpty {
            Text("Nothing here yet. You can also drop things into the Sanctuary folder in the Files app.")
                .foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
        }
        LazyVStack(spacing: 4) {
            ForEach(library.items) { row($0) }
        }
        .confirmationDialog("Delete \u{201C}\(doomed?.title ?? "")\u{201D} from this iPhone?", isPresented: deleting, titleVisibility: .visible) {
            Button("Delete", role: .destructive) { if let doomed { library.delete(doomed) } }
        } message: {
            Text("This can't be undone.")
        }
        .alert("Rename", isPresented: Binding(get: { naming != nil }, set: { if !$0 { naming = nil } }), presenting: naming) { item in
            TextField("Title", text: $name)
            Button("Save") { library.rename(item, to: name) }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("Changes the title in the app and on the website. Leave it empty to go back to the file's own name.")
        }
    }

    private var deleting: Binding<Bool> { Binding(get: { doomed != nil }, set: { if !$0 { doomed = nil } }) }

    private func row(_ item: MediaItem) -> some View {
        HStack(spacing: 12) {
            cover(item)
                .frame(width: 84, height: 48)
                .clipShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(item.title).font(.body.weight(.medium)).lineLimit(2)
                if let done = maker.progress[item.id] {
                    ProgressView(value: done) { Text(done > 0 ? "Making a smaller copy" : "Waiting to make a smaller copy").font(.footnote) }
                } else {
                    Text(detail(item)).font(.footnote).foregroundStyle(Theme.quiet)
                }
            }
            Spacer(minLength: 0)
            Menu {
                Button { name = item.title; naming = item } label: { Label("Rename", systemImage: "pencil") }
                if item.isVideo { smallCopy(item) }
                Button(role: .destructive) { doomed = item } label: { Label("Delete", systemImage: "trash") }
            } label: {
                Image(systemName: "ellipsis").frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .accessibilityLabel("Options for \(item.title)")
        }
        .padding(.vertical, 4)
    }

    private func detail(_ item: MediaItem) -> String {
        let size = ByteCountFormatter.string(fromByteCount: item.size, countStyle: .file)
        guard item.small > 0 else { return "\(item.ext.uppercased()), \(size)" }
        return "\(item.ext.uppercased()), \(size) + \(ByteCountFormatter.string(fromByteCount: item.small, countStyle: .file)) smaller copy"
    }

    @ViewBuilder private func smallCopy(_ item: MediaItem) -> some View {
        if maker.progress[item.id] != nil {
            Button { maker.cancel(item) } label: { Label("Stop making the smaller copy", systemImage: "xmark") }
        } else if item.small > 0 {
            Button { library.deleteSmall(item) } label: { Label("Delete the smaller copy", systemImage: "arrow.uturn.backward") }
        } else {
            Button { maker.make(item) } label: { Label("Make a smaller copy", systemImage: "arrow.down.right.and.arrow.up.left") }
        }
    }

    @ViewBuilder private func cover(_ item: MediaItem) -> some View {
        if item.art, let image = UIImage(contentsOfFile: Paths.art.appendingPathComponent(item.id + ".jpg").path) {
            Color.clear.overlay { Image(uiImage: image).resizable().scaledToFill() }.clipped()
        } else {
            ZStack {
                Theme.card
                Image(systemName: item.isVideo ? "film" : "music.note").foregroundStyle(Theme.accent)
            }
        }
    }
}
