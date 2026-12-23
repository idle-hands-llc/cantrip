import AppKit
import ApplicationServices

struct PasteWindow: Equatable {
    let pid: pid_t
    let window: CFTypeRef

    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.pid == rhs.pid && CFEqual(lhs.window, rhs.window)
    }
}

enum HostPasteError: String, Error {
    case accessibilityDenied = "Accessibility permission is unavailable"
    case unknownDestination = "no reliable Stop destination"
    case destinationChanged = "focused window changed after Stop"
    case emptyText = "no text to paste"
    case clipboardUnreadable = "at least one clipboard item could not be saved"
    case clipboardChanged = "clipboard changed before paste"
    case clipboardWriteFailed = "clipboard write failed"
    case clipboardRestoreFailed = "clipboard restore failed"
    case dispatchExpired = "paste dispatch deadline expired"
    case keyDispatchFailed = "could not post the paste shortcut"
}

typealias PasteboardItemData = [(NSPasteboard.PasteboardType, Data?)]

protocol HostPasteboard {
    var changeCount: Int { get }
    func readItems() -> [PasteboardItemData]?
    func clearContents() -> Int
    func writeObjects(_ objects: [NSPasteboardWriting]) -> Bool
}

extension NSPasteboard: HostPasteboard {
    func readItems() -> [PasteboardItemData]? {
        pasteboardItems?.map { item in item.types.map { ($0, item.data(forType: $0)) } }
    }
}

/// Supplies the dictation when an app reads it, so the old clipboard is not restored too early.
private final class Transcript: NSObject, NSPasteboardItemDataProvider, @unchecked Sendable {
    private let text: String
    private let lock = NSLock()
    private var read = false
    var wasRead: Bool { lock.withLock { read } }

    init(_ text: String) { self.text = text }

    func pasteboard(_ pasteboard: NSPasteboard?, item: NSPasteboardItem, provideDataForType type: NSPasteboard.PasteboardType) {
        item.setString(text, forType: type)
        lock.withLock { read = true }
    }
}

final class HostPaste {
    static let injectedEventTag: Int64 = 0x43414E54524950

    private let board: () -> HostPasteboard
    private let focusedWindow: () -> Result<PasteWindow, HostPasteError>
    private let now: () -> Date
    private let wait: (useconds_t) -> Void
    private let canPost: () -> Bool
    private let postKey: (CGEvent) -> Void
    private let queue = DispatchQueue(label: "sh.cantrip.paste-tx", qos: .userInteractive)

    // Main thread only. Remember the first Stop result until the capture is reset, even after use.
    private var destination: Result<(token: String, window: PasteWindow), HostPasteError>?
    private var terminating = false
    private var clipboardMutation = false
    private var terminationReply: (() -> Void)?

    init(board: @escaping () -> HostPasteboard, focusedWindow: @escaping () -> Result<PasteWindow, HostPasteError>,
         now: @escaping () -> Date = { Date() }, wait: @escaping (useconds_t) -> Void = { usleep($0) },
         canPost: @escaping () -> Bool = { CGPreflightPostEventAccess() },
         postKey: @escaping (CGEvent) -> Void = { $0.post(tap: .cghidEventTap) }) {
        self.board = board
        self.focusedWindow = focusedWindow
        self.now = now
        self.wait = wait
        self.canPost = canPost
        self.postKey = postKey
    }

    func captureDestination() -> Result<String, HostPasteError> {
        guard !terminating else { return .failure(.unknownDestination) }
        if let destination {
            // Recheck focus: a delayed Stop from an earlier stream may have filled this slot.
            return destination.flatMap { captured in
                if let error = checkDestination(captured.token) { return .failure(error) }
                return .success(captured.token)
            }
        }
        let captured = focusedWindow().map { (token: UUID().uuidString, window: $0) }
        destination = captured
        return captured.map { $0.token }
    }

    func invalidateDestination() {
        destination = nil
    }

    /// Only a transaction that has begun mutating the board can delay normal termination.
    func deferTerminationForClipboardRestore(_ reply: @escaping () -> Void) -> Bool {
        terminating = true
        guard clipboardMutation else { return false }
        terminationReply = reply
        return true
    }

    private func checkDestination(_ token: String) -> HostPasteError? {
        guard !terminating, case .success(let captured)? = destination, captured.token == token else {
            return .unknownDestination
        }
        switch focusedWindow() {
        case .success(let current): return current == captured.window ? nil : .destinationChanged
        case .failure(let error): return error
        }
    }

    /// Runs off-main; holds the serial queue through rollback/restore but acknowledges dispatch first.
    /// The change count detects intervening copies; it cannot make check-and-write atomic.
    func deliver(token: String, text: String, deadline: Date, dispatched: (HostPasteError?, Bool) -> Void,
                 restored: (Result<Bool, HostPasteError>) -> Void) {
        let transcript = Transcript(text)
        queue.sync {
            var mutation: (board: HostPasteboard, count: Int, snapshot: [NSPasteboardItem], keys: [CGEvent])?
            var error: HostPasteError? = {
                let prepared: Result<[CGEvent], HostPasteError> = DispatchQueue.main.sync {
                    if let error = checkDestination(token) { return .failure(error) }
                    guard !text.isEmpty else { return .failure(.emptyText) }
                    guard now() < deadline else { return .failure(.dispatchExpired) }
                    guard let keys = makeCmdV() else { return .failure(.keyDispatchFailed) }
                    return .success(keys)
                }
                let keys: [CGEvent]
                switch prepared {
                case .success(let events): keys = events
                case .failure(let error): return error
                }

                // Another app's lazy provider can block these reads; never run them on main.
                let pb = self.board()
                let count = pb.changeCount
                guard let snapshot = snapshotItems(pb) else { return .clipboardUnreadable }
                let item = NSPasteboardItem()
                guard item.setDataProvider(transcript, forTypes: [.string]) else { return .clipboardWriteFailed }
                return DispatchQueue.main.sync {
                    let allowed = canPost()
                    if let error = checkDestination(token) { return error }
                    guard allowed else { return .keyDispatchFailed }
                    guard pb.changeCount == count else { return .clipboardChanged }
                    guard now() < deadline else { return .dispatchExpired }
                    clipboardMutation = true
                    let cleared = pb.clearContents()
                    mutation = (pb, cleared, snapshot, keys)
                    guard pb.changeCount == cleared else { return .clipboardChanged }
                    guard now() < deadline else { return .dispatchExpired }
                    return pb.writeObjects([item]) ? nil : .clipboardWriteFailed
                }
            }()

            if error == nil, let mutation {
                wait(15_000)
                error = DispatchQueue.main.sync {
                    let allowed = canPost()
                    if let error = checkDestination(token) { return error }
                    guard allowed else { return .keyDispatchFailed }
                    guard mutation.board.changeCount == mutation.count else { return .clipboardChanged }
                    guard now() < deadline else { return .dispatchExpired }
                    mutation.keys.forEach(postKey) // Core Graphics does not acknowledge receipt by the destination app.
                    return nil
                }
            }
            DispatchQueue.main.sync {
                if case .success(let captured)? = destination, captured.token == token {
                    // Refuse further Stops until reset so a consumed token cannot be replaced mid-stream.
                    destination = .failure(.unknownDestination)
                }
            }
            dispatched(error, mutation != nil)

            guard let (board, count, snapshot, _) = mutation else { return }
            if error == nil {
                // Another process may read first, so always allow the receiving app some time.
                wait(500_000)
                var waited = 500_000
                while !transcript.wasRead, board.changeCount == count, waited < 2_000_000 {
                    wait(20_000)
                    waited += 20_000
                }
                if waited > 500_000 { wait(50_000) } // Let a read that just started finish.
            }
            restored(DispatchQueue.main.sync {
                defer {
                    clipboardMutation = false
                    if let reply = terminationReply {
                        terminationReply = nil
                        DispatchQueue.main.async { reply() }
                    }
                }
                guard board.changeCount == count else { return .success(false) }
                let cleared = board.clearContents()
                guard board.changeCount == cleared else { return .success(false) }
                if !snapshot.isEmpty, !board.writeObjects(snapshot) { return .failure(.clipboardRestoreFailed) }
                return .success(true)
            })
        }
    }

    private func snapshotItems(_ board: HostPasteboard) -> [NSPasteboardItem]? {
        guard let items = board.readItems() else { return nil }
        var snapshot: [NSPasteboardItem] = []
        for pairs in items {
            let item = NSPasteboardItem()
            for (type, data) in pairs {
                if let data, !item.setData(data, forType: type) { return nil }
            }
            // A nil representation is fine only if the original item can still be restored.
            guard !item.types.isEmpty else { return nil }
            snapshot.append(item)
        }
        return snapshot
    }

    private func makeCmdV() -> [CGEvent]? {
        guard canPost(), let source = CGEventSource(stateID: .combinedSessionState),
              let down = CGEvent(keyboardEventSource: source, virtualKey: 9, keyDown: true),
              let up = CGEvent(keyboardEventSource: source, virtualKey: 9, keyDown: false) else {
            return nil
        }
        let keys = [down, up]
        for key in keys {
            key.flags = .maskCommand
            key.setIntegerValueField(.eventSourceUserData, value: Self.injectedEventTag)
        }
        return keys
    }
}
