import Darwin
import FluidAudio
import Foundation

enum LocalRecognitionState: String, Sendable {
    case loading, ready
    case modelError = "model_error"
}

enum ModelLoadState: Equatable, Sendable {
    case downloading(Double), loading, ready, failed(String)
}

protocol LocalRecognitionEngine: Sendable {
    func readiness() async -> LocalRecognitionState
    func transcribeWAV(_ wavData: Data) async throws -> String
}

/// NVIDIA Parakeet TDT 0.6B v3 on CoreML via FluidAudio.
actor ParakeetEngine: LocalRecognitionEngine {
    static let supportedModels: Set<String> = [
        "istupakov/parakeet-tdt-0.6b-v3-onnx",
        "nemo-parakeet-tdt-0.6b-v3",
        "parakeet-tdt-0.6b-v3",
    ]

    typealias TranscribeFile = @Sendable (URL) async throws -> String

    typealias LoadProgress = @Sendable (ModelLoadState) -> Void
    typealias LoadModel = @Sendable (@escaping LoadProgress) async throws -> TranscribeFile
    private let loadModel: LoadModel
    private var loadProgress: ModelLoadState = .loading
    private var onLoadProgress: (@Sendable (ModelLoadState) async -> Void)?
    private var transcribeFile: TranscribeFile?
    private var loadingTask: Task<Void, Never>?
    private var loadWaiters: [UUID: CheckedContinuation<TranscribeFile, Error>] = [:]
    private var state: LocalRecognitionState = .loading {
        didSet { if state != oldValue { onReadinessChange?(state) } }
    }
    private var onReadinessChange: (@Sendable (LocalRecognitionState) -> Void)?

    init(loadModel: @escaping LoadModel = { progress in
        let models = try await AsrModels.downloadAndLoad(version: .v3) { snapshot in
            switch snapshot.phase {
            case .listing, .downloading: progress(.downloading(snapshot.fractionCompleted))
            case .compiling: progress(.loading)
            }
        }
        progress(.loading)
        let mgr = AsrManager(config: .default)
        try await mgr.loadModels(models)
        return { url in
            var decoderState = try TdtDecoderState()
            let result = try await mgr.transcribe(url, decoderState: &decoderState)
            return result.text
        }
    }) {
        self.loadModel = loadModel
    }

    func readiness() -> LocalRecognitionState { state }

    func warmup(onReadinessChange: @escaping @Sendable (LocalRecognitionState) -> Void) async {
        self.onReadinessChange = onReadinessChange
        onReadinessChange(state)
        _ = try? await ensureLoaded()
    }

    func loadForSetup(onProgress: @escaping @Sendable (ModelLoadState) async -> Void) async throws {
        onLoadProgress = onProgress
        defer { onLoadProgress = nil }
        if loadingTask != nil { await onProgress(loadProgress) }
        _ = try await ensureLoaded()
    }

    private func ensureLoaded() async throws -> TranscribeFile {
        // Cancel only the request's wait, not the shared model load or other waiters.
        let id = UUID()
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { waiter in
                if Task.isCancelled {
                    waiter.resume(throwing: CancellationError())
                } else if let transcribeFile {
                    waiter.resume(returning: transcribeFile)
                } else {
                    loadWaiters[id] = waiter
                    if loadingTask == nil {
                        state = .loading
                        loadingTask = Task { await finishLoading() }
                    }
                }
            }
        } onCancel: {
            Task { await self.cancelLoadWaiter(id) }
        }
    }

    private func finishLoading() async {
        // FluidAudio reports progress from arbitrary queues. Deliver those updates
        // in order before allowing setup or recognition waiters to proceed.
        let (updates, sink) = AsyncStream<ModelLoadState>.makeStream(bufferingPolicy: .bufferingNewest(1))
        loadProgress = .loading
        let reportProgress = Task {
            for await progress in updates {
                loadProgress = progress
                await onLoadProgress?(progress)
            }
        }
        let result: Result<TranscribeFile, Error>
        do {
            result = .success(try await loadModel { sink.yield($0) })
        } catch {
            result = .failure(error)
        }
        sink.finish()
        await reportProgress.value
        transcribeFile = try? result.get()
        state = transcribeFile == nil ? .modelError : .ready
        loadingTask = nil
        let waiters = loadWaiters
        loadWaiters.removeAll()
        for waiter in waiters.values { waiter.resume(with: result) }
    }

    private func cancelLoadWaiter(_ id: UUID) {
        loadWaiters.removeValue(forKey: id)?.resume(throwing: CancellationError())
    }

    func transcribeWAV(_ wavData: Data) async throws -> String {
        let transcribe = try await ensureLoaded()
        try Task.checkCancellation()
        let tmp = FileManager.default.temporaryDirectory
            .appendingPathComponent("cantrip-\(UUID().uuidString).wav")
        defer { try? FileManager.default.removeItem(at: tmp) }
        return try await withTaskCancellationHandler {
            try Task.checkCancellation()
            try wavData.write(to: tmp, options: .atomic)
            try Task.checkCancellation()
            let text = try await transcribe(tmp)
            try Task.checkCancellation()
            return text
        } onCancel: {
            // FluidAudio may not observe cancellation immediately; remove the name now.
            try? FileManager.default.removeItem(at: tmp)
        }
    }
}

/// One recognition exchange on an already accepted host connection. Once the WAV is
/// read, the serial queue owns the fd until the disconnect source's cancel handler.
private final class RecognitionConnection: @unchecked Sendable {
    private let fd: Int32
    private let deadline: Date
    private let queue = DispatchQueue(label: "sh.cantrip.host-recognition", qos: .utility)
    private var disconnect: DispatchSourceRead?
    private var work: Task<Void, Never>?

    init(fd: Int32, deadline: Date) {
        self.fd = fd
        self.deadline = deadline
    }

    func start(_ operation: @escaping @Sendable () async -> [String: String]) {
        queue.async {
            let source = DispatchSource.makeReadSource(fileDescriptor: self.fd, queue: self.queue)
            self.disconnect = source
            source.setCancelHandler { [fd = self.fd] in close(fd) }
            // After the request there must be no further input: readability is EOF or trailing bytes.
            source.setEventHandler { self.finish() }
            source.resume()

            guard self.deadline.timeIntervalSinceNow > 0, !self.peerEventPending() else {
                self.finish()
                return
            }
            self.queue.asyncAfter(deadline: .now() + self.deadline.timeIntervalSinceNow) { [weak self] in
                self?.finish()
            }
            self.work = Task.detached(priority: .userInitiated) { [weak self] in
                guard !Task.isCancelled else { return }
                let response = await operation()
                guard !Task.isCancelled, let self else { return }
                self.queue.async { self.finish(response) }
            }
        }
    }

    private func finish(_ response: [String: String]? = nil) {
        guard let source = disconnect else { return }
        disconnect = nil
        work?.cancel()
        work = nil
        defer { source.cancel() }
        // A completion queued before the disconnect callback must not win over EOF.
        if let response, deadline.timeIntervalSinceNow > 0, !peerEventPending() {
            HostRecognition.writeReply(response, fd: fd, deadline: deadline)
        }
    }

    private func peerEventPending() -> Bool {
        var pfd = pollfd(fd: fd, events: Int16(POLLIN), revents: 0)
        return poll(&pfd, 1, 0) != 0
    }
}

enum HostRecognition {
    private static let maxAudioBytes = 64 << 20
    private static let maxResultBytes = 1 << 20

    /// The bounded control line has already been consumed. Recognition owns the fd from here.
    static func serve(fd: Int32, request: [String: String], engine: any LocalRecognitionEngine) {
        var transferred = false
        defer { if !transferred { close(fd) } }
        guard let milliseconds = request["deadline_ms"].flatMap(Int64.init),
              (1...Int64.max / 1_000_000).contains(milliseconds) else { return }
        let deadline = Date(timeIntervalSince1970: Double(milliseconds) / 1000)
        guard deadline.timeIntervalSinceNow > 0,
              fcntl(fd, F_SETFL, O_NONBLOCK) != -1 else { return }

        var wav: Data?
        if request["action"] == "asr_transcribe" {
            guard let size = request["wav_bytes"].flatMap(Int.init), (1...maxAudioBytes).contains(size) else {
                writeReply(["state": "invalid_audio"], fd: fd, deadline: deadline)
                return
            }
            guard let data = UnixSocket.readExactly(fd: fd, count: size, deadline: deadline) else { return }
            wav = data
        }
        let model = request["model"] ?? ""
        if !model.isEmpty && !ParakeetEngine.supportedModels.contains(model) {
            writeReply(["state": "unsupported_model"], fd: fd, deadline: deadline)
            return
        }

        let audio = wav
        transferred = true
        RecognitionConnection(fd: fd, deadline: deadline).start {
            guard let audio else { return ["state": (await engine.readiness()).rawValue] }
            do {
                let text = try await engine.transcribeWAV(audio)
                return text.utf8.count < maxResultBytes ? ["text": text] : ["state": "result_too_large"]
            } catch {
                if await engine.readiness() == .modelError {
                    return ["state": "model_error"]
                }
                return ["state": "recognition_error"]
            }
        }
    }

    fileprivate static func writeReply(_ reply: [String: String], fd: Int32, deadline: Date) {
        guard var frame = try? JSONSerialization.data(withJSONObject: reply) else { return }
        if frame.count >= maxResultBytes {
            frame = Data(#"{"state":"result_too_large"}"#.utf8)
        }
        frame.append(0x0A)
        UnixSocket.writeAll(fd: fd, data: frame, deadline: deadline)
    }
}
