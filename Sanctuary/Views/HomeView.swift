import SwiftUI

/// The whole app: the server on top, the library below. Unfolded, they sit side by side.
/// Nothing tappable goes in the top-right corner, because the iPhone Duo's camera is there.
struct HomeView: View {
    @State private var showingRunning = false

    var body: some View {
        GeometryReader { space in
            if space.size.width > 700 {
                HStack(alignment: .top, spacing: 0) {
                    ScrollView { column { server } }.frame(maxWidth: 460)
                    ScrollView { column { LibraryView() } }
                }
            } else {
                ScrollView { column { server; LibraryView().padding(.top, 16) } }
            }
        }
        .font(.text(17))
        .background(Color.black.ignoresSafeArea())
        .sheet(isPresented: $showingRunning) { KeepRunningView() }
    }

    private func column<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 18) { content() }
            .padding(20)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity)
    }

    @ViewBuilder private var server: some View {
        Text("Sanctuary").font(.heading(42, .largeTitle)).kerning(-0.8)
        SetupCard()
        ServerPanel { showingRunning = true }
    }
}

/// On or off, the address, the password and how long it's been running, all in one place.
private struct ServerPanel: View {
    @EnvironmentObject private var server: ServerController
    let showRunning: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 16) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(title).font(.heading(27, .title2))
                    Text(detail).font(.text(15, .medium, .subheadline)).foregroundStyle(Theme.quiet)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .accessibilityElement(children: .combine)
                Spacer(minLength: 0)
                PowerButton(on: server.isOn, colour: colour) { server.isOn ? server.stop() : server.start() }
            }
            .padding(20)

            if server.status.phase == .online {
                line
                AddressRow(address: server.status.url)
                line
                PasswordRow()
            }
            line
            Button(action: showRunning) {
                HStack {
                    Text(running)
                    Spacer()
                    Image(systemName: "chevron.right").font(.footnote.bold()).foregroundStyle(Theme.quiet)
                }
                .padding(.horizontal, 20)
                .frame(minHeight: 56)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
        }
        .background(Theme.card, in: RoundedRectangle(cornerRadius: 28, style: .continuous))
    }

    private var line: some View { Rectangle().fill(Color.white.opacity(0.07)).frame(height: 1).padding(.leading, 20) }
    private var healthy: Bool { server.status.phase == .online && server.status.reachable == true }
    private var colour: Color { !server.isOn ? Color.white.opacity(0.12) : healthy ? Theme.accent : Theme.warn }

    private var running: String {
        guard server.isOn, let since = server.since else { return "Background and overnight" }
        let stops = server.interruptions.count
        return "On for \(Date().timeIntervalSince(since).spoken)" + (stops == 0 ? "" : ", interrupted \(stops == 1 ? "once" : "\(stops) times")")
    }

    private var title: String {
        guard server.isOn else { return "Off" }
        switch server.status.phase {
        case .online: return healthy ? "On" : "Almost there"
        case .signin, .approve, .enable: return "One thing to do"
        case .retrying: return "Reconnecting"
        default: return "Starting"
        }
    }

    private var detail: String {
        guard server.isOn else { return "Turn on to watch from anywhere" }
        switch server.status.phase {
        case .online where healthy:
            let watching = server.status.watching
            return watching == 0 ? "Ready to watch" : watching == 1 ? "1 device watching" : "\(watching) devices watching"
        case .signin, .approve, .enable: return "See the step above"
        case .retrying: return "The connection dropped"
        default: return "This can take a while"
        }
    }
}

private struct PowerButton: View {
    let on: Bool
    let colour: Color
    let action: () -> Void
    var body: some View {
        Button(action: action) {
            Image(systemName: "power")
                .font(.system(size: 25, weight: .bold))
                .foregroundStyle(on ? Theme.onAccent : .white)
                .frame(width: 64, height: 64)
                .background(colour, in: Circle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(on ? "Turn off" : "Turn on")
    }
}

private struct AddressRow: View {
    let address: String
    @State private var copied = false

    var body: some View {
        HStack(spacing: 4) {
            Button {
                UIPasteboard.general.string = address
                copied = true
                DispatchQueue.main.asyncAfter(deadline: .now() + 2) { copied = false }
            } label: {
                VStack(alignment: .leading, spacing: 3) {
                    Text(copied ? "Copied" : "Address, tap to copy")
                        .font(.text(13, .medium, .footnote)).foregroundStyle(copied ? Theme.accent : Theme.quiet)
                    Text(address.replacingOccurrences(of: "https://", with: ""))
                        .font(.text(17, .semibold)).lineLimit(1).minimumScaleFactor(0.6)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if let url = URL(string: address) {
                ShareLink(item: url) { symbol("square.and.arrow.up") }.accessibilityLabel("Share the address")
                Button { UIApplication.shared.open(url) } label: { symbol("arrow.up.right") }.accessibilityLabel("Open the website")
            }
        }
        .padding(.leading, 20).padding(.trailing, 10).padding(.vertical, 12)
    }

    private func symbol(_ name: String) -> some View {
        Image(systemName: name).font(.system(size: 18, weight: .semibold)).frame(width: 44, height: 44).contentShape(Rectangle())
    }
}

private struct PasswordRow: View {
    @State private var password = Secrets.shared.password
    @State private var changing = false
    @State private var draft = ""

    var body: some View {
        HStack {
            VStack(alignment: .leading, spacing: 3) {
                Text("Password").font(.text(13, .medium, .footnote)).foregroundStyle(Theme.quiet)
                Text(password).font(.text(17, .semibold)).textSelection(.enabled)
            }
            Spacer()
            Button("Change") { draft = ""; changing = true }
                .font(.text(16, .semibold)).frame(minWidth: 44, minHeight: 44)
        }
        .padding(.horizontal, 20).padding(.vertical, 12)
        .alert("New password", isPresented: $changing) {
            TextField("At least 8 characters", text: $draft).textInputAutocapitalization(.never).autocorrectionDisabled()
            Button("Save") { save(draft.trimmingCharacters(in: .whitespacesAndNewlines)) }
            Button("Make one for me") { save(Secrets.newPassword()) }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("Everyone who is signed in will need the new password.")
        }
    }

    private func save(_ text: String) {
        guard text.count >= 8 else {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) {
                Presenter.alert("That's too short", "Your address is on the public internet, so use at least 8 characters.")
            }
            return
        }
        Secrets.shared.setPassword(text)
        password = text
    }
}

/// The step that needs the person, if there is one.
private struct SetupCard: View {
    @EnvironmentObject private var server: ServerController

    var body: some View {
        switch server.status.phase {
        case .signin:
            step("Get your free web address",
                 "A free service called Tailscale gives this iPhone its own web address. Sign in with your Apple or Google account to get one. You only do this once.",
                 "Sign in")
        case .approve:
            step("Approve this iPhone", "Your Tailscale account asks you to approve new devices. Find \u{201C}sanctuary\u{201D} in the list and approve it.", "Open the list")
        case .enable:
            step("Let your address open anywhere",
                 "On the next page, turn on Funnel (and HTTPS, if it asks). That lets any web browser reach your address. Your password still keeps strangers out.",
                 "Continue")
        case .retrying where !server.status.problem.isEmpty: trouble(server.status.problem, title: "What went wrong")
        case .online where server.status.reachable == false: trouble(server.status.why ?? "", title: "Latest check")
        default: EmptyView()
        }
    }

    private func trouble(_ text: String, title: String) -> some View {
        Card {
            Text(title).font(.text(17, .semibold))
            Text(text).font(.text(14, .medium, .footnote)).foregroundStyle(Theme.quiet).textSelection(.enabled)
        }
    }

    private func step(_ title: String, _ text: String, _ button: String) -> some View {
        Card {
            Text(title).font(.heading(23, .title3))
            Text(text).foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
            BigButton(title: button) { Presenter.web(server.status.link) }
        }
    }
}

struct Card<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 12) { content }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.card, in: RoundedRectangle(cornerRadius: 28, style: .continuous))
    }
}

struct BigButton: View {
    let title: String
    let action: () -> Void
    var body: some View {
        Button(action: action) {
            Text(title)
                .font(.heading(18, .headline))
                .frame(maxWidth: .infinity, minHeight: 52)
                .background(Theme.accent, in: Capsule())
                .foregroundStyle(Theme.onAccent)
        }
        .buttonStyle(.plain)
    }
}
