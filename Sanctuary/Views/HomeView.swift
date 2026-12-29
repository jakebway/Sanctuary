import SwiftUI

/// The whole app: status on top, library below. Unfolded, they sit side by side.
/// Nothing tappable goes in the top-right corner, because the iPhone Duo's camera is there.
struct HomeView: View {
    @EnvironmentObject private var server: ServerController
    @State private var sheet: Sheet?

    enum Sheet: String, Identifiable { case running, help; var id: String { rawValue } }

    var body: some View {
        GeometryReader { space in
            if space.size.width > 700 {
                HStack(alignment: .top, spacing: 0) {
                    ScrollView { column { controls } }
                    ScrollView { column { LibraryView() } }
                }
            } else {
                ScrollView { column { controls; LibraryView() } }
            }
        }
        .background(Color.black.ignoresSafeArea())
        .sheet(item: $sheet) { which in
            switch which {
            case .running: KeepRunningView()
            case .help: HelpView()
            }
        }
    }

    private func column<Content: View>(@ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 16) { content() }
            .padding(20)
            .frame(maxWidth: 560)
            .frame(maxWidth: .infinity)
    }

    @ViewBuilder private var controls: some View {
        Text("Sanctuary").font(.largeTitle.bold())
        PowerCard()
        if server.isOn { SetupCard() }
        if server.status.phase == .online { AddressCard(address: server.status.url) }
        if !server.isOn, !server.hasBeenOnline { WelcomeCard() }
        MenuRow(title: "Keep it running", detail: "Background and overnight", icon: "moon.stars.fill") { sheet = .running }
        MenuRow(title: "Help", detail: "How it works, and fixes", icon: "questionmark.circle.fill") { sheet = .help }
    }
}

struct Card<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 12) { content }
            .padding(18)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.card, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
    }
}

struct BigButton: View {
    let title: String
    let icon: String
    let action: () -> Void
    var body: some View {
        Button(action: action) {
            Label(title, systemImage: icon)
                .font(.headline)
                .frame(maxWidth: .infinity, minHeight: 50)
                .background(Theme.accent, in: RoundedRectangle(cornerRadius: 15, style: .continuous))
                .foregroundStyle(Theme.onAccent)
        }
        .buttonStyle(.plain)
    }
}

struct MenuRow: View {
    let title: String
    let detail: String
    let icon: String
    let action: () -> Void
    var body: some View {
        Button(action: action) {
            HStack(spacing: 14) {
                Image(systemName: icon).font(.title3).foregroundStyle(Theme.accent).frame(width: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.headline)
                    Text(detail).font(.subheadline).foregroundStyle(Theme.quiet)
                }
                Spacer()
                Image(systemName: "chevron.right").font(.footnote.bold()).foregroundStyle(Theme.quiet)
            }
            .padding(16)
            .frame(maxWidth: .infinity)
            .background(Theme.card, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

/// The big switch.
private struct PowerCard: View {
    @EnvironmentObject private var server: ServerController

    var body: some View {
        Card {
            HStack(spacing: 14) {
                Circle().fill(color).frame(width: 14, height: 14)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.title2.bold())
                    Text(detail).font(.subheadline).foregroundStyle(Theme.quiet)
                }
            }
            .accessibilityElement(children: .combine)
            if server.isOn {
                Button { server.stop() } label: {
                    Label("Turn off", systemImage: "power")
                        .font(.headline)
                        .frame(maxWidth: .infinity, minHeight: 50)
                        .background(Color.white.opacity(0.1), in: RoundedRectangle(cornerRadius: 15, style: .continuous))
                }
                .buttonStyle(.plain)
            } else {
                BigButton(title: "Turn on", icon: "power") { server.start() }
            }
        }
    }

    private var healthy: Bool { server.status.phase == .online && server.status.reachable == true }
    private var color: Color { !server.isOn ? Color(white: 0.4) : healthy ? Theme.good : Theme.warn }

    private var title: String {
        guard server.isOn else { return "Off" }
        switch server.status.phase {
        case .online: return healthy ? "On" : server.status.reachable == nil ? "Almost there" : "Waking up your address"
        case .signin, .approve, .enable: return "One thing to do"
        case .retrying: return "Reconnecting"
        default: return "Starting"
        }
    }

    private var detail: String {
        guard server.isOn else { return "Your movies and music stay on this iPhone." }
        switch server.status.phase {
        case .online where healthy:
            let watching = server.status.watching
            let who = watching == 0 ? "Ready to watch" : watching == 1 ? "1 device is watching" : "\(watching) devices are watching"
            guard let since = server.since else { return who }
            return "\(who). On for \(Date().timeIntervalSince(since).spoken)."
        case .online where server.status.reachable == nil: return "This can take a while. Sanctuary will turn green when it's ready."
        case .online: return "This can take a while. You can leave this screen, and Sanctuary keeps trying."
        case .signin, .approve, .enable: return "See the step below."
        case .certificate: return "Making your address secure. This can take a while."
        case .retrying: return "The connection dropped. Trying again."
        default: return "This can take a while."
        }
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
        case .retrying where !server.status.problem.isEmpty: trouble(server.status.problem)
        case .online where server.status.reachable == false: trouble(server.status.why ?? "", title: "Latest check")
        default:
            EmptyView()
        }
    }

    private func trouble(_ text: String, title: String = "What went wrong") -> some View {
        Card {
            Text(title).font(.headline)
            Text(text).font(.footnote).foregroundStyle(Theme.quiet).textSelection(.enabled)
        }
    }

    private func step(_ title: String, _ text: String, _ button: String) -> some View {
        Card {
            Text(title).font(.title3.bold())
            Text(text).foregroundStyle(Theme.quiet).fixedSize(horizontal: false, vertical: true)
            BigButton(title: button, icon: "arrow.right") { Presenter.web(server.status.link) }
        }
    }
}

private struct WelcomeCard: View {
    var body: some View {
        Card {
            Text("How it works").font(.title3.bold())
            line("1", "Add movies or music to this iPhone.")
            line("2", "Turn Sanctuary on. It gives you a free web address.")
            line("3", "Open that address on any computer, phone or TV with a web browser, and press play.")
        }
    }

    private func line(_ number: String, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text(number).font(.headline).foregroundStyle(Theme.accent)
            Text(text).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The web address and password to type on the other device.
private struct AddressCard: View {
    let address: String
    @State private var password = Secrets.shared.password
    @State private var changing = false
    @State private var draft = ""
    @State private var copied = false

    var body: some View {
        Card {
            Text("Open this on any device").font(.subheadline).foregroundStyle(Theme.quiet)
            Text(address.replacingOccurrences(of: "https://", with: ""))
                .font(.title3.bold()).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 10) {
                small(copied ? "Copied" : "Copy", "doc.on.doc") {
                    UIPasteboard.general.string = address
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 2) { copied = false }
                }
                if let url = URL(string: address) {
                    ShareLink(item: url) { smallLabel("Share", "square.and.arrow.up") }.buttonStyle(.plain)
                    small("Try it", "safari") { UIApplication.shared.open(url) }
                }
            }
            Divider().padding(.vertical, 4)
            Text("Password").font(.subheadline).foregroundStyle(Theme.quiet)
            HStack {
                Text(password).font(.title3.monospaced().bold()).textSelection(.enabled)
                Spacer()
                Button("Change") { draft = ""; changing = true }.frame(minHeight: 44)
            }
        }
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

    private func small(_ title: String, _ icon: String, _ action: @escaping () -> Void) -> some View {
        Button(action: action) { smallLabel(title, icon) }.buttonStyle(.plain)
    }

    private func smallLabel(_ title: String, _ icon: String) -> some View {
        VStack(spacing: 4) {
            Image(systemName: icon).font(.body.bold())
            Text(title).font(.footnote.weight(.semibold))
        }
        .frame(maxWidth: .infinity, minHeight: 56)
        .background(Color.white.opacity(0.1), in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }
}
