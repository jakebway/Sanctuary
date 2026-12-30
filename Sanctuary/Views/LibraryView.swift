import SwiftUI

struct LibraryView: View {
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var maker: SmallCopyMaker
    @State private var doomed: MediaItem?
    @State private var naming: MediaItem?
    @State private var name = ""

    private var videos: [MediaItem] { library.items.filter(\.isVideo) }
    private var songs: [MediaItem] { library.items.filter { !$0.isVideo } }

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack {
                Text("Library").font(.heading(30, .title)).kerning(-0.4)
                Spacer()
                addButton
            }
            if library.items.isEmpty {
                Text("Your movies and music will show up here.").foregroundStyle(Theme.quiet)
            }
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), spacing: 14, alignment: .top)], alignment: .leading, spacing: 20) {
                ForEach(videos) { tile($0) }
            }
            if !songs.isEmpty {
                Text("Music").font(.heading(22, .title3)).padding(.top, 6)
                LazyVStack(spacing: 0) { ForEach(songs) { song($0) } }
            }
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

    private var addButton: some View {
        Menu {
            Button { library.pickFiles() } label: { Label("Files", systemImage: "folder") }
            Button { library.pickPhotos() } label: { Label("Photos", systemImage: "photo.on.rectangle") }
            Divider()
            Button { library.showInFiles() } label: { Label("Open Sanctuary\u{2019}s folder", systemImage: "arrow.up.forward.app") }
        } label: {
            HStack(spacing: 7) {
                Text(library.adding ? "Adding" : "Media")
                if library.adding { ProgressView().controlSize(.small).tint(Theme.onAccent) } else { Image(systemName: "plus").font(.system(size: 15, weight: .heavy)) }
            }
            .font(.heading(17, .headline))
            .foregroundStyle(Theme.onAccent)
            .padding(.horizontal, 18)
            .frame(minHeight: 44)
            .background(Theme.accent, in: Capsule())
        }
        .disabled(library.adding)
        .accessibilityLabel(library.adding ? "Adding media" : "Add media")
    }

    private var deleting: Binding<Bool> { Binding(get: { doomed != nil }, set: { if !$0 { doomed = nil } }) }

    private func tile(_ item: MediaItem) -> some View {
        Menu { choices(item) } label: {
            VStack(alignment: .leading, spacing: 8) {
                cover(item)
                    .aspectRatio(16 / 9, contentMode: .fit)
                    .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Theme.rim(0)))
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.title).font(.text(16, .semibold)).lineLimit(2).multilineTextAlignment(.leading)
                    detail(item)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(item.title), options")
    }

    private func song(_ item: MediaItem) -> some View {
        Menu { choices(item) } label: {
            HStack(spacing: 14) {
                Image(systemName: "music.note").foregroundStyle(Theme.accent).frame(width: 24)
                Text(item.title).lineLimit(1)
                Spacer(minLength: 0)
                Image(systemName: "ellipsis").foregroundStyle(Theme.quiet)
            }
            .frame(minHeight: 48)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder private func detail(_ item: MediaItem) -> some View {
        if let done = maker.progress[item.id] {
            ProgressView(value: done).tint(Theme.accent)
            Text(done > 0 ? "Making a smaller copy" : "Waiting").font(.text(13, .medium, .footnote)).foregroundStyle(Theme.quiet)
        } else {
            Text(size(item.size) + (item.small > 0 ? " + \(size(item.small)) copy" : ""))
                .font(.text(13, .medium, .footnote)).foregroundStyle(Theme.quiet)
        }
    }

    private func size(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file) }

    @ViewBuilder private func choices(_ item: MediaItem) -> some View {
        Button { name = item.title; naming = item } label: { Label("Rename", systemImage: "pencil") }
        if item.isVideo {
            if maker.progress[item.id] != nil {
                Button { maker.cancel(item) } label: { Label("Stop making the smaller copy", systemImage: "xmark") }
            } else if item.small > 0 {
                Button { library.deleteSmall(item) } label: { Label("Delete the smaller copy", systemImage: "arrow.uturn.backward") }
            } else {
                Button { maker.make(item) } label: { Label("Make a smaller copy", systemImage: "arrow.down.right.and.arrow.up.left") }
            }
        }
        Button(role: .destructive) { doomed = item } label: { Label("Delete", systemImage: "trash") }
    }

    @ViewBuilder private func cover(_ item: MediaItem) -> some View {
        if item.art, let image = UIImage(contentsOfFile: Paths.art.appendingPathComponent(item.id + ".jpg").path) {
            Color.clear.overlay { Image(uiImage: image).resizable().scaledToFill() }.clipped()
        } else {
            LinearGradient(colors: [Theme.accent.opacity(0.45), Theme.card], startPoint: .topLeading, endPoint: .bottomTrailing)
                .overlay { Text(String(item.title.prefix(1)).uppercased()).font(.heading(40, .largeTitle)).foregroundStyle(.white.opacity(0.75)) }
        }
    }
}
