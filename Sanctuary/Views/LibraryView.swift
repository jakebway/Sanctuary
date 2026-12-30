import SwiftUI

struct LibraryView: View {
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var lightener: Lightener
    @State private var doomed: MediaItem?
    @State private var naming: MediaItem?
    @State private var name = ""
    @State private var captioning: MediaItem?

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
        .sheet(item: $captioning) { CaptionsView(item: $0) }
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
        VStack(alignment: .leading, spacing: 8) {
            Button { Player.shared.open(item) } label: {
                cover(item)
                    .aspectRatio(16 / 9, contentMode: .fit)
                    .overlay {
                        Image(systemName: "play.fill")
                            .font(.system(size: 19, weight: .bold))
                            .foregroundStyle(.white)
                            .frame(width: 48, height: 48)
                            .background(.black.opacity(0.45), in: Circle())
                            .overlay(Circle().strokeBorder(Theme.rim(0.4)))
                    }
                    .overlay(alignment: .bottomLeading) { progress(item) }
                    .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Theme.rim(0)))
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .contextMenu { choices(item) }
            .accessibilityLabel("Play \(item.title)")
            HStack(alignment: .top, spacing: 4) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.title).font(.text(16, .semibold)).lineLimit(2).multilineTextAlignment(.leading)
                    detail(item)
                }
                Spacer(minLength: 0)
                more(item)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func more(_ item: MediaItem) -> some View {
        Menu { choices(item) } label: {
            Image(systemName: "ellipsis").foregroundStyle(Theme.quiet).frame(width: 40, height: 40).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(item.title), options")
    }

    @ViewBuilder private func progress(_ item: MediaItem) -> some View {
        if let p = library.positions[item.id], p.duration > 0 {
            GeometryReader { box in
                Rectangle().fill(Theme.accent).frame(width: box.size.width * min(1, p.at / p.duration), height: 4)
                    .frame(maxHeight: .infinity, alignment: .bottom)
            }
        }
    }

    private func song(_ item: MediaItem) -> some View {
        HStack(spacing: 0) {
            Button { Player.shared.open(item) } label: {
                HStack(spacing: 14) {
                    Image(systemName: "play.fill").foregroundStyle(Theme.accent).frame(width: 24)
                    Text(item.title).lineLimit(1)
                    Spacer(minLength: 0)
                }
                .frame(minHeight: 48)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            more(item)
        }
    }

    @ViewBuilder private func detail(_ item: MediaItem) -> some View {
        if let current = lightener.current, current.id == item.id {
            ProgressView(value: current.done).tint(Theme.accent)
            Text("Making it lighter, \(Int(current.done * 100))%").monospacedDigit().font(.text(13, .medium, .footnote)).foregroundStyle(Theme.quiet)
        } else {
            HStack(spacing: 8) {
                Text(size(item.currentSize)).font(.text(13, .medium, .footnote)).foregroundStyle(Theme.quiet)
                if item.lightened == true {
                    Text("Lightened")
                        .font(.text(11, .semibold, .caption2))
                        .foregroundStyle(Theme.gold)
                        .padding(.horizontal, 7).padding(.vertical, 2)
                        .background(Theme.gold.opacity(0.1), in: Capsule())
                        .overlay(Capsule().strokeBorder(Theme.gold.opacity(0.45)))
                        .shadow(color: Theme.gold.opacity(0.2), radius: 6)
                }
            }
            .lineLimit(1)
        }
    }

    private func size(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file) }

    @ViewBuilder private func choices(_ item: MediaItem) -> some View {
        if item.isVideo { Button { captioning = item } label: { Label("Captions", systemImage: "captions.bubble") } }
        Button { name = item.title; naming = item } label: { Label("Rename", systemImage: "pencil") }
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
