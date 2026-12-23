import AppKit
import CoreGraphics
import XCTest
@testable import CantripApp

final class HostPasteTests: XCTestCase {
    private final class Fixture {
        private var nativeBoard: NSPasteboard?
        var board: NSPasteboard {
            if let nativeBoard { return nativeBoard }
            let created = NSPasteboard.withUniqueName()
            nativeBoard = created
            return created
        }

        var focus: Result<PasteWindow, HostPasteError> = .success(PasteWindow(pid: 10, window: "first" as NSString))
        var now = Date(timeIntervalSince1970: 0)
        var keys: [CGEvent] = []
        var canPost = true
        var onWait: (useconds_t) -> Void = { _ in }
        lazy var paste = makePaste(board)

        deinit { nativeBoard?.releaseGlobally() }

        func makePaste(_ board: HostPasteboard) -> HostPaste {
            HostPaste(board: { board }, focusedWindow: { [unowned self] in self.focus },
                      now: { [unowned self] in self.now },
                      wait: { [unowned self] in self.onWait($0) }, canPost: { [unowned self] in self.canPost },
                      postKey: { [unowned self] in self.keys.append($0) })
        }
    }

    private final class PasteboardFixture: HostPasteboard {
        var changeCount = 0
        var items: [PasteboardItemData]?
        var failWrite = 0
        var onRead: () -> Void = {}

        init(_ items: [PasteboardItemData]?) { self.items = items }

        func readItems() -> [PasteboardItemData]? {
            let saved = items
            onRead()
            return saved
        }

        func clearContents() -> Int {
            items = []
            changeCount += 1
            return changeCount
        }

        func writeObjects(_ objects: [NSPasteboardWriting]) -> Bool {
            if failWrite > 0 {
                failWrite -= 1
                return false
            }
            items = (objects as? [NSPasteboardItem])?.map { item in
                item.types.map { ($0, item.data(forType: $0)) }
            }
            return items != nil
        }
    }

    private final class DeliveryResult: @unchecked Sendable {
        var dispatch: HostPasteError?
        var restored: Result<Bool, HostPasteError>?
    }

    private struct TestTimeout: Error { let expectation: String }

    private func waitForSignal(_ signal: XCTestExpectation) throws {
        guard XCTWaiter.wait(for: [signal], timeout: 2) == .completed else {
            throw TestTimeout(expectation: signal.expectationDescription)
        }
    }

    private func startDelivery(_ fixture: Fixture, token: String, text: String = "synthetic\nwords",
                               deadline: Date = .distantFuture,
                               dispatched: @escaping (HostPasteError?, Bool) -> Void = { _, _ in }) -> () throws -> DeliveryResult {
        let finished = expectation(description: "paste completes")
        let result = DeliveryResult()
        let paste = fixture.paste
        DispatchQueue.global().async {
            withExtendedLifetime(fixture) {
                paste.deliver(token: token, text: text, deadline: deadline, dispatched: { error, pending in
                    result.dispatch = error
                    dispatched(error, pending)
                }, restored: { result.restored = $0 })
            }
            finished.fulfill()
        }
        return {
            try self.waitForSignal(finished)
            return result
        }
    }

    private func deliver(_ fixture: Fixture, token: String, text: String = "synthetic\nwords") throws -> DeliveryResult {
        try startDelivery(fixture, token: token, text: text)()
    }

    func testDestinationCapturedAtStopAndOnlyCmdVIsPosted() throws {
        let f = Fixture()
        _ = f.board.clearContents()
        let previousStop = try f.paste.captureDestination().get()
        f.paste.invalidateDestination() // A new capture starts in the first window.
        f.focus = .success(PasteWindow(pid: 10, window: "second" as NSString))
        let atStop = try f.paste.captureDestination().get()
        XCTAssertNotEqual(previousStop, atStop)
        let stale = try deliver(f, token: previousStop)
        XCTAssertEqual(stale.dispatch, .unknownDestination)
        XCTAssertEqual(try f.paste.captureDestination().get(), atStop)
        let result = try deliver(f, token: atStop)
        XCTAssertNil(result.dispatch)
        XCTAssertEqual(try result.restored?.get(), true)
        XCTAssertEqual(f.board.pasteboardItems?.count ?? 0, 0)
        XCTAssertEqual(f.keys.map(\.type), [.keyDown, .keyUp])
        XCTAssertEqual(f.keys.map { $0.getIntegerValueField(.keyboardEventKeycode) }, [9, 9])
        XCTAssertTrue(f.keys.allSatisfy { $0.flags == .maskCommand })
        let reused = try deliver(f, token: atStop, text: "")
        XCTAssertEqual(reused.dispatch, .unknownDestination)
        XCTAssertThrowsError(try f.paste.captureDestination().get())
        f.paste.invalidateDestination()
        let empty = try deliver(f, token: try f.paste.captureDestination().get(), text: "")
        XCTAssertEqual(empty.dispatch, .emptyText)
        XCTAssertEqual(f.keys.count, 2)
    }

    func testSwitchAfterStopRefusesSamePIDInADifferentWindowAndNoEmptyShortcut() throws {
        let f = Fixture()
        _ = f.board.clearContents()
        for text in ["synthetic", ""] {
            f.paste.invalidateDestination()
            f.focus = .success(PasteWindow(pid: 10, window: "first" as NSString))
            let atStop = try f.paste.captureDestination().get()
            let before = f.board.changeCount
            f.focus = .success(PasteWindow(pid: 10, window: "second" as NSString))
            XCTAssertThrowsError(try f.paste.captureDestination().get()) {
                XCTAssertEqual($0 as? HostPasteError, .destinationChanged)
            }
            let result = try deliver(f, token: atStop, text: text)
            XCTAssertEqual(result.dispatch, .destinationChanged)
            XCTAssertEqual(f.board.changeCount, before)
        }
        XCTAssertTrue(f.keys.isEmpty)
    }

    func testNextRecordingRefusesConflictingDestinationAfterDelayedStop() throws {
        let f = Fixture()
        let original = Data("original".utf8)
        let board = PasteboardFixture([[(.string, original)]])
        f.paste = f.makePaste(board)
        let firstWindow = f.focus
        let secondWindow = PasteWindow(pid: 10, window: "second" as NSString)
        let stopA = try f.paste.captureDestination().get()

        f.paste.invalidateDestination() // Recording B starts before A's delayed duplicate is handled.
        let delayedA = try f.paste.captureDestination().get()
        XCTAssertNotEqual(delayedA, stopA)
        f.focus = .success(secondWindow)
        let stopB = f.paste.captureDestination()
        f.focus = firstWindow
        if case .success(let token) = stopB { // Exercise the wrong-window delivery if B was given a token.
            _ = try deliver(f, token: token)
        }
        XCTAssertThrowsError(try stopB.get()) { XCTAssertEqual($0 as? HostPasteError, .destinationChanged) }
        XCTAssertTrue(f.keys.isEmpty)
        XCTAssertEqual(board.changeCount, 0)
        XCTAssertEqual(board.items?.first?.first?.1, original)
        XCTAssertEqual(try f.paste.captureDestination().get(), delayedA)

        f.paste.invalidateDestination()
        f.focus = .success(secondWindow)
        let fresh = try f.paste.captureDestination().get()
        XCTAssertNotEqual(fresh, delayedA)
        let result = try deliver(f, token: fresh)
        XCTAssertNil(result.dispatch)
        XCTAssertEqual(try result.restored?.get(), true)
    }

    func testNewCaptureInvalidatesTargetAndPermissionDenialRefusesPaste() throws {
        let f = Fixture()
        let before = f.board.changeCount
        let old = try f.paste.captureDestination().get()
        f.paste.invalidateDestination()
        let stale = try deliver(f, token: old)
        XCTAssertEqual(stale.dispatch, .unknownDestination)
        f.focus = .failure(.accessibilityDenied)
        XCTAssertThrowsError(try f.paste.captureDestination().get()) { XCTAssertEqual($0 as? HostPasteError, .accessibilityDenied) }
        f.focus = .success(PasteWindow(pid: 10, window: "first" as NSString))
        XCTAssertThrowsError(try f.paste.captureDestination().get()) { XCTAssertEqual($0 as? HostPasteError, .accessibilityDenied) }
        f.paste.invalidateDestination()
        let atStop = try f.paste.captureDestination().get()
        f.focus = .failure(.accessibilityDenied)
        XCTAssertThrowsError(try f.paste.captureDestination().get()) { XCTAssertEqual($0 as? HostPasteError, .accessibilityDenied) }
        let denied = try deliver(f, token: atStop, text: "")
        XCTAssertEqual(denied.dispatch, .accessibilityDenied)
        XCTAssertEqual(f.board.changeCount, before)
        XCTAssertTrue(f.keys.isEmpty)
    }

    func testNativePasteboardRestoresMultipleItemsAndTypesInOrder() throws {
        let f = Fixture()
        let binary = NSPasteboard.PasteboardType("dev.cantrip.fixture")
        let first = NSPasteboardItem(), second = NSPasteboardItem()
        XCTAssertTrue(first.setString("first", forType: .string))
        XCTAssertTrue(first.setData(Data([0, 1]), forType: binary))
        XCTAssertTrue(second.setString("second", forType: .string))
        _ = f.board.clearContents()
        XCTAssertTrue(f.board.writeObjects([first, second]))
        let result = try deliver(f, token: try f.paste.captureDestination().get())
        XCTAssertNil(result.dispatch)
        XCTAssertEqual(try result.restored?.get(), true)
        let restored = try XCTUnwrap(f.board.pasteboardItems)
        XCTAssertEqual(restored.map(\.types), [[.string, binary], [.string]])
        XCTAssertEqual(restored.map { $0.string(forType: .string) }, ["first", "second"])
        XCTAssertEqual(restored.first?.data(forType: binary), Data([0, 1]))
    }

    func testSlowAppPastesTheDictationNotThePreviousClipboard() throws {
        let f = Fixture()
        _ = f.board.clearContents()
        XCTAssertTrue(f.board.setString("previous", forType: .string))
        var waited: useconds_t = 0
        var pasted: String?
        f.onWait = { [unowned f] in
            guard !f.keys.isEmpty else { return }
            waited += $0
            if waited >= 1_000_000, pasted == nil { pasted = f.board.string(forType: .string) }
        }
        let result = try deliver(f, token: try f.paste.captureDestination().get(), text: "dictated")
        XCTAssertNil(result.dispatch)
        XCTAssertEqual(pasted ?? f.board.string(forType: .string), "dictated")
        XCTAssertEqual(try result.restored?.get(), true)
        XCTAssertEqual(f.board.string(forType: .string), "previous")
    }

    func testUnreadableRepresentationIsSkippedButUnreadableItemOrBoardIsNotModified() throws {
        let f = Fixture()
        let missing = NSPasteboard.PasteboardType("dev.cantrip.unavailable")
        let readable = Data("original".utf8)
        let partlyReadable = PasteboardFixture([[(missing, nil), (.string, readable)]])
        f.paste = f.makePaste(partlyReadable)
        let result = try deliver(f, token: try f.paste.captureDestination().get())
        XCTAssertNil(result.dispatch)
        XCTAssertEqual(try result.restored?.get(), true)
        XCTAssertEqual(partlyReadable.items?.first?.map { $0.0 }, [.string])
        XCTAssertEqual(partlyReadable.items?.first?.first?.1, readable)

        let unreadable: [[PasteboardItemData]?] = [nil, [[(.string, readable)], [(missing, nil)]]]
        for items in unreadable {
            let board = PasteboardFixture(items)
            f.paste = f.makePaste(board)
            f.keys = []
            let result = try deliver(f, token: try f.paste.captureDestination().get())
            XCTAssertEqual(result.dispatch, .clipboardUnreadable)
            XCTAssertTrue(f.keys.isEmpty)
            XCTAssertEqual(board.changeCount, 0)
        }
    }

    func testPostingPermissionDeniedBeforeWriteLeavesClipboardUntouchedAndLateDenialRollsBack() throws {
        let original = Data("original".utf8)
        for initiallyAllowed in [false, true] {
            let f = Fixture()
            let board = PasteboardFixture([[(.string, original)]])
            f.paste = f.makePaste(board)
            f.canPost = initiallyAllowed
            f.onWait = { [unowned f] _ in f.canPost = false }
            let result = try deliver(f, token: try f.paste.captureDestination().get())
            XCTAssertEqual(result.dispatch, .keyDispatchFailed)
            if initiallyAllowed {
                XCTAssertEqual(try result.restored?.get(), true)
            } else {
                XCTAssertNil(result.restored)
                XCTAssertEqual(board.changeCount, 0)
            }
            XCTAssertEqual(board.items?.first?.first?.1, original)
            XCTAssertTrue(f.keys.isEmpty)
        }
    }

    func testFailedWriteDoesNotSendKeysAndReportsRestoreFailure() throws {
        let f = Fixture()
        for failWrite in [1, 2] {
            let board = PasteboardFixture([[(.string, Data("original".utf8))]])
            board.failWrite = failWrite
            f.paste = f.makePaste(board)
            let result = try deliver(f, token: try f.paste.captureDestination().get())
            XCTAssertEqual(result.dispatch, .clipboardWriteFailed)
            if failWrite == 2 {
                XCTAssertThrowsError(try result.restored?.get()) { XCTAssertEqual($0 as? HostPasteError, .clipboardRestoreFailed) }
            } else {
                XCTAssertEqual(try result.restored?.get(), true)
            }
            XCTAssertTrue(f.keys.isEmpty)
        }
    }

    func testClipboardChangeDuringSnapshotOrBeforeKeysOrRestorePreservesNewCopy() throws {
        let original = Data("original".utf8), newer = Data("new copy".utf8)
        enum CopyDuring: CaseIterable { case snapshot, beforeKeys, beforeRestore }
        for copyDuring in CopyDuring.allCases {
            let f = Fixture()
            let board = PasteboardFixture([[(.string, original)]])
            f.paste = f.makePaste(board)
            let change = { [weak board] in
                _ = board?.clearContents()
                board?.items = [[(.string, newer)]]
            }
            if copyDuring == .snapshot { board.onRead = change }
            f.onWait = { [unowned f] _ in
                if (copyDuring == .beforeKeys && f.keys.isEmpty) || (copyDuring == .beforeRestore && !f.keys.isEmpty) {
                    change()
                }
            }
            let result = try deliver(f, token: try f.paste.captureDestination().get())
            XCTAssertEqual(result.dispatch, copyDuring == .beforeRestore ? nil : .clipboardChanged)
            XCTAssertEqual(f.keys.count, copyDuring == .beforeRestore ? 2 : 0)
            XCTAssertEqual(board.items?.first?.first?.1, newer)
            if copyDuring != .snapshot { XCTAssertEqual(try result.restored?.get(), false) }
        }
    }

    func testStalledSnapshotDoesNotBlockMainOrWriteAfterDeadlineNewCaptureOrQuit() throws {
        enum Interruption: CaseIterable { case deadline, newCapture, quit }
        let original = Data("original".utf8)
        for interruption in Interruption.allCases {
            let f = Fixture()
            let board = PasteboardFixture([[(.string, original)]])
            f.paste = f.makePaste(board)
            let reading = expectation(description: "snapshot read started")
            let release = DispatchSemaphore(value: 0)
            board.onRead = {
                guard !Thread.isMainThread else { return XCTFail("snapshot read ran on main") }
                reading.fulfill()
                release.wait()
            }
            defer { release.signal() }
            let token = try f.paste.captureDestination().get()
            let deadline = f.now.addingTimeInterval(1)
            let finish = startDelivery(f, token: token, deadline: deadline)
            try waitForSignal(reading)

            var replacement: String?
            switch interruption {
            case .deadline:
                f.now = deadline
            case .newCapture:
                f.paste.invalidateDestination()
                replacement = try f.paste.captureDestination().get()
            case .quit:
                XCTAssertFalse(f.paste.deferTerminationForClipboardRestore { XCTFail("nothing to restore") })
            }
            release.signal()
            let result = try finish()
            XCTAssertEqual(result.dispatch, interruption == .deadline ? .dispatchExpired : .unknownDestination)
            XCTAssertNil(result.restored)
            XCTAssertEqual(board.changeCount, 0)
            XCTAssertEqual(board.items?.first?.first?.1, original)
            XCTAssertTrue(f.keys.isEmpty)
            if let replacement { XCTAssertEqual(try f.paste.captureDestination().get(), replacement) }
        }
    }

    func testQuitAfterDispatchWaitsForRestoreAndPreservesNewerCopy() throws {
        let original = Data("original".utf8), newer = Data("new copy".utf8)
        for newerCopy in [false, true] {
            let f = Fixture()
            let board = PasteboardFixture([[(.string, original)]])
            f.paste = f.makePaste(board)
            let restoring = expectation(description: "entered restore delay after dispatch ack")
            let release = DispatchSemaphore(value: 0)
            f.onWait = { [unowned f] _ in
                guard !f.keys.isEmpty else { return }
                restoring.fulfill()
                _ = release.wait(timeout: .now() + 2)
            }
            defer { release.signal() }
            let finish = startDelivery(f, token: try f.paste.captureDestination().get()) { error, pending in
                XCTAssertNil(error)
                XCTAssertTrue(pending)
            }
            try waitForSignal(restoring)
            let dictated = try XCTUnwrap(board.items?.first?.first?.1)
            XCTAssertNotEqual(dictated, original)
            let replied = expectation(description: "quit can proceed after clipboard handling")
            var atReply: Data?
            XCTAssertTrue(f.paste.deferTerminationForClipboardRestore {
                atReply = board.items?.first?.first?.1
                replied.fulfill()
            })
            XCTAssertNil(atReply)
            if newerCopy {
                _ = board.clearContents()
                board.items = [[(.string, newer)]]
            }
            release.signal()
            let result = try finish()
            try waitForSignal(replied)
            XCTAssertEqual(try result.restored?.get(), !newerCopy)
            XCTAssertEqual(atReply, newerCopy ? newer : original)
            XCTAssertEqual(f.keys.count, 2)
        }
    }

    func testLateFocusChangeRestoresOnlyWhileStillOwningClipboard() throws {
        let original = Data("original".utf8), newer = Data("new copy".utf8)
        for newerCopy in [false, true] {
            let f = Fixture()
            let board = PasteboardFixture([[(.string, original)]])
            f.paste = f.makePaste(board)
            f.onWait = { [unowned f] _ in
                f.focus = .success(PasteWindow(pid: 11, window: "other" as NSString))
                if newerCopy {
                    _ = board.clearContents()
                    board.items = [[(.string, newer)]]
                }
            }
            let result = try deliver(f, token: try f.paste.captureDestination().get())
            XCTAssertEqual(result.dispatch, .destinationChanged)
            XCTAssertEqual(try result.restored?.get(), !newerCopy)
            XCTAssertEqual(board.items?.first?.first?.1, newerCopy ? newer : original)
            XCTAssertTrue(f.keys.isEmpty)
        }
    }
}
