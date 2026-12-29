import SwiftUI

struct LibraryView: View {
    @EnvironmentObject private var library: LibraryStore
    @State private var doomed: MediaItem?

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
                Text("\(item.ext.uppercased()), \(ByteCountFormatter.string(fromByteCount: item.size, countStyle: .file))")
                    .font(.footnote).foregroundStyle(Theme.quiet)
            }
            Spacer(minLength: 0)
            Menu {
                Button(role: .destructive) { doomed = item } label: { Label("Delete", systemImage: "trash") }
            } label: {
                Image(systemName: "ellipsis").frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .accessibilityLabel("Options for \(item.title)")
        }
        .padding(.vertical, 4)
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
