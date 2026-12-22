import AppKit
import Darwin
import Foundation
import ServiceManagement

enum LoginItemStatus {
    case enabled, requiresApproval, notRegistered
}

@MainActor
protocol LoginItemService {
    var status: LoginItemStatus { get }
    func register() throws
    func openSettings()
    func unregister() throws
}

@MainActor
struct MainAppLoginItem: LoginItemService {
    private let service = SMAppService.mainApp

    var status: LoginItemStatus {
        switch service.status {
        case .enabled: return .enabled
        case .requiresApproval: return .requiresApproval
        default: return .notRegistered // macOS reports notFound for an app that was never registered.
        }
    }

    func register() throws { try service.register() }

    func openSettings() { SMAppService.openSystemSettingsLoginItems() }

    func unregister() throws {
        if service.status != .notRegistered && service.status != .notFound {
            try service.unregister()
        }
    }
}

@MainActor
enum MacLifecycle {
    static func remove(loginItem: any LoginItemService, quit: () throws -> Void) throws {
        try loginItem.unregister()
        try quit()
    }

    static func restart(appPIDs: [pid_t], cli: URL, environment: [String: String], quit: () throws -> Void) throws {
        if !appPIDs.isEmpty {
            var info = proc_bsdinfo()
            let size = Int32(MemoryLayout.size(ofValue: info))
            guard appPIDs.count == 1, let state = try? StatusJSON.read(cli: cli, environment: environment).state,
                  let pid = pid_t(exactly: state.pid), pid > 0,
                  proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &info, size) == size,
                  info.pbi_ppid == appPIDs[0] else {
                throw QuitError.unknownDaemon
            }
            switch state.phase {
            case "idle": break
            case "listening", "transcribing", "pasting", "preview": throw QuitError.daemonNotIdle(state.phase)
            default: throw QuitError.unknownDaemon
            }
        }
        try quit()
    }

    // Invoked by the bundled CLI, without launching another menu, setup window or daemon.
    static func run(_ option: String) {
        guard option == "--remove-setup" || option == "--quit-for-restart" else { return }
        do {
            if option == "--remove-setup" {
                try remove(loginItem: MainAppLoginItem()) { try quit(runningApps()) }
            } else {
                let apps = try runningApps()
                // Check the caller's socket, not any socket the helper might discover in a login shell.
                let cli = Bundle.main.bundleURL.appendingPathComponent("Contents/MacOS/cantrip")
                try restart(appPIDs: apps.map(\.processIdentifier), cli: cli,
                            environment: ProcessInfo.processInfo.environment) { try quit(apps) }
            }
            exit(EXIT_SUCCESS)
        } catch {
            FileHandle.standardError.write(Data("\(error.localizedDescription)\n".utf8))
            exit(EXIT_FAILURE)
        }
    }

    private static func runningApps() throws -> [NSRunningApplication] {
        guard let id = Bundle.main.bundleIdentifier else { throw QuitError.notBundled }
        let bundle = Bundle.main.bundleURL.resolvingSymlinksInPath()
        return NSRunningApplication.runningApplications(withBundleIdentifier: id).filter {
            $0.processIdentifier != ProcessInfo.processInfo.processIdentifier
                && $0.bundleURL?.resolvingSymlinksInPath() == bundle
                && !$0.isTerminated
        }
    }

    private static func quit(_ apps: [NSRunningApplication]) throws {
        for app in apps where !app.terminate() && !app.isTerminated {
            throw QuitError.didNotQuit
        }
        let deadline = Date().addingTimeInterval(10)
        while apps.contains(where: { !$0.isTerminated }) {
            guard Date() < deadline else { throw QuitError.didNotQuit }
            RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        }
    }

    private enum QuitError: LocalizedError {
        case notBundled, didNotQuit, unknownDaemon, daemonNotIdle(String)

        var errorDescription: String? {
            switch self {
            case .notBundled: return "This command requires Cantrip.app."
            case .didNotQuit: return "Cantrip did not quit. Quit it from the menu bar and retry."
            case .unknownDaemon:
                return "Cannot verify the running Cantrip app's daemon on the CLI's socket. Finish or cancel dictation, then quit Cantrip from the menu bar before retrying."
            case .daemonNotIdle(let phase):
                return "Cantrip's daemon is \(phase); finish or cancel dictation before restarting."
            }
        }
    }
}
