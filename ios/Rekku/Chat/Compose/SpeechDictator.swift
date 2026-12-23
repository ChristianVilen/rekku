import AVFoundation
import Foundation
import Observation
import Speech
import UIKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "dictation")

/// Dictation for prompts. The recognition runs on the device.
///
/// The words go into the `spoken` part of a `ChatDraft` while the owner speaks. When the dictation
/// ends, they become a part of the typed text. Only one dictation runs in the app at a time.
@MainActor
@Observable
final class SpeechDictator {
  enum State: Equatable, Sendable {
    case idle
    case starting
    /// The first dictation in a language downloads its speech model.
    case downloading(percent: Int)
    case listening
    /// The microphone goes off, and the recognizer works on the last words.
    case finishing
    case permissionDenied(String)
    case failed(String)
  }

  private(set) var state: State = .idle
  /// Normalized `0...1` RMS level from the microphone while listening.
  private(set) var audioLevel: Float = 0

  /// `true` while the owner can speak, or soon can.
  var isListening: Bool {
    switch state {
    case .starting, .downloading, .listening: true
    case .idle, .finishing, .permissionDenied, .failed: false
    }
  }

  var isFinishing: Bool { state == .finishing }

  /// `true` until the draft has its last words.
  var isActive: Bool { isListening || isFinishing }

  /// The dictator that started last.
  private static weak var current: SpeechDictator?

  /// Goes up when a dictation starts or ends. Work of an older dictation compares it and stops.
  @ObservationIgnored private var sessionID = 0
  @ObservationIgnored private var draft: ChatDraft?
  @ObservationIgnored private var sessionTask: Task<Void, Never>?
  @ObservationIgnored private var finishTask: Task<Void, Never>?
  @ObservationIgnored private var capture: AudioCapture?
  @ObservationIgnored private var analyzer: SpeechAnalyzer?
  @ObservationIgnored private var observers: [any NSObjectProtocol] = []

  private static let defaultTechnicalTerms = [
    "Chasm", "worktree", "git", "commit", "rebase", "branch",
    "SwiftUI", "Xcode", "PR", "refactor", "build", "tests",
  ]

  init() {}

  #if DEBUG
    init(previewState: State, audioLevel: Float = 0) {
      self.state = previewState
      self.audioLevel = audioLevel
    }
  #endif

  func clearError() {
    guard !isActive else { return }
    state = .idle
  }

  /// Starts to write spoken words into `draft`. A dictation in another chat finishes first and
  /// keeps its text there.
  func start(into draft: ChatDraft, contextualStrings: [String] = []) {
    guard !isActive else { return }
    let previous = Self.current === self ? nil : Self.current
    previous?.finish()
    Self.current = self
    sessionID += 1
    let session = sessionID
    self.draft = draft
    state = .starting

    sessionTask = Task {
      while let previous, previous.isActive, sessionID == session {
        try? await Task.sleep(for: .milliseconds(50))
      }
      guard sessionID == session else { return }
      do {
        #if DEBUG
          if ProcessInfo.processInfo.arguments.contains("-demoDictation") {
            try await playDemoSession(session)
          } else {
            try await runSession(session, contextualStrings: contextualStrings)
          }
        #else
          try await runSession(session, contextualStrings: contextualStrings)
        #endif
        guard sessionID == session else { return }
        end(.idle)
      } catch {
        guard sessionID == session else { return }
        logger.error("Dictation failed: \(error.localizedDescription, privacy: .public)")
        end(.failed("Dictation stopped: \(error.localizedDescription)"))
      }
    }
  }

  /// Stops the microphone and keeps the text. `isActive` stays `true` until the last words are in
  /// the draft, at most 1.5 seconds.
  func finish() {
    switch state {
    case .starting, .downloading:
      end(.idle)
    case .listening:
      state = .finishing
      audioLevel = 0
      let session = sessionID
      finishTask = Task {
        // The microphone delivers its audio in pieces of about 0.1 seconds. Without this wait, the
        // piece with the end of the last word is lost.
        try? await Task.sleep(for: .milliseconds(150))
        guard sessionID == session else { return }
        stopCapture()
        try? await Task.sleep(for: .milliseconds(1350))
        guard sessionID == session else { return }
        logger.error("The last words did not come in time.")
        end(.idle)
      }
    case .idle, .finishing, .permissionDenied, .failed:
      break
    }
  }

  /// Stops at once and drops the spoken text.
  func cancel() {
    guard isActive else { return }
    draft?.spoken = ""
    end(.idle)
  }

  private func end(_ newState: State) {
    sessionID += 1
    sessionTask?.cancel()
    sessionTask = nil
    finishTask?.cancel()
    finishTask = nil
    stopCapture()
    for observer in observers {
      NotificationCenter.default.removeObserver(observer)
    }
    observers = []
    if let analyzer {
      Task { await analyzer.cancelAndFinishNow() }
    }
    analyzer = nil
    draft?.keepSpoken()
    draft = nil
    audioLevel = 0
    state = newState
  }

  private func stopCapture() {
    guard let capture else { return }
    DictationAudioSession.shared.stop(capture)
    self.capture = nil
  }

  #if DEBUG
    /// "Hears" one word each 300 milliseconds, without the microphone. One more word comes after
    /// `finish()`, as with the real recognizer.
    private func playDemoSession(_ session: Int) async throws {
      state = .listening
      var words = "please use the city name in the tests too".split(separator: " ")[...]
      while state == .listening {
        try await Task.sleep(for: .milliseconds(300))
        guard sessionID == session else { return }
        guard state == .listening, let word = words.popFirst() else { continue }
        audioLevel = .random(in: 0.2...0.9)
        hear(word)
      }
      try await Task.sleep(for: .milliseconds(600))
      guard sessionID == session, let word = words.popFirst() else { return }
      hear(word)
    }

    private func hear(_ word: Substring) {
      guard let draft else { return }
      draft.spoken += draft.spoken.isEmpty ? "\(word)" : " \(word)"
    }
  #endif

  // MARK: - Session

  /// Returns after the last result.
  private func runSession(_ session: Int, contextualStrings: [String]) async throws {
    let isAllowed = await Self.requestMicrophonePermission()
    guard sessionID == session else { return }
    guard isAllowed else {
      end(
        .permissionDenied("Microphone access is off. Turn it on in Settings to dictate prompts."))
      return
    }
    // Not before the permission, because its alert also makes the app inactive.
    observeSystem()

    guard let locale = await Self.supportedLocale() else { throw DictationError.noLanguage }
    guard sessionID == session else { return }
    let transcriber = DictationTranscriber(locale: locale, preset: .progressiveLongDictation)
    try await installModel(for: transcriber, session: session)
    guard sessionID == session else { return }
    guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber])
    else { throw DictationError.noModel }

    let analyzer = SpeechAnalyzer(
      modules: [transcriber],
      options: SpeechAnalyzer.Options(priority: .userInitiated, modelRetention: .lingering))
    let context = AnalysisContext()
    context.contextualStrings[.general] = Self.mergedContextualStrings(contextualStrings)
    try await analyzer.setContext(context)
    guard sessionID == session else { return }

    let (inputs, continuation) = AsyncStream.makeStream(of: AnalyzerInput.self)
    let capture = AudioCapture(format: format, inputs: continuation)
    self.analyzer = analyzer
    self.capture = capture
    // Loads the model while the microphone starts. The stream keeps the audio until then.
    let analysis = Task { try await Self.analyze(inputs, with: analyzer) }

    try await DictationAudioSession.shared.start(capture) { [weak self] level in
      Task { @MainActor [weak self] in
        guard let self, sessionID == session, state == .listening else { return }
        audioLevel = level
      }
    }
    guard sessionID == session else { return }
    observe(.AVAudioEngineConfigurationChange, object: capture.engine)
    state = .listening

    var finalText = ""
    for try await result in transcriber.results {
      guard sessionID == session else { return }
      let text = String(result.text.characters)
      // After silence, the recognizer can end with an invented word, such as "No", that covers no
      // audio. A release of the mic would send it. Punctuation after a text also covers no audio.
      if result.range.duration == .zero, finalText.isEmpty || text.contains(where: \.isLetter) {
        continue
      }
      // A final result covers the same audio as the volatile results before it. The results bring
      // their own spaces.
      if result.isFinal { finalText += text }
      draft?.spoken = (result.isFinal ? finalText : finalText + text)
        .trimmingCharacters(in: .whitespacesAndNewlines)
    }
    try await analysis.value
  }

  private nonisolated static func analyze(
    _ inputs: AsyncStream<AnalyzerInput>, with analyzer: SpeechAnalyzer
  ) async throws {
    do {
      if let end = try await analyzer.analyzeSequence(inputs) {
        try await analyzer.finalizeAndFinish(through: end)
      } else {
        await analyzer.cancelAndFinishNow()
      }
    } catch {
      // Else the results never end.
      await analyzer.cancelAndFinishNow()
      throw error
    }
  }

  /// Downloads the speech model when the device does not have it. The download goes on when the
  /// dictation ends, so that the next one can use it.
  private func installModel(for transcriber: DictationTranscriber, session: Int) async throws {
    guard
      let request = try await AssetInventory.assetInstallationRequest(supporting: [transcriber])
    else { return }
    let installation = Task { try await request.downloadAndInstall() }
    let progress = Task {
      while !Task.isCancelled, sessionID == session {
        state = .downloading(percent: Int(request.progress.fractionCompleted * 100))
        try? await Task.sleep(for: .milliseconds(250))
      }
    }
    defer { progress.cancel() }
    try await installation.value
    guard sessionID == session else { return }
    state = .starting
  }

  private static func supportedLocale() async -> Locale? {
    if let locale = await DictationTranscriber.supportedLocale(equivalentTo: .current) {
      return locale
    }
    return await DictationTranscriber.supportedLocale(equivalentTo: Locale(identifier: "en-US"))
  }

  private func observeSystem() {
    observe(UIApplication.willResignActiveNotification)
    observe(AVAudioSession.interruptionNotification) { notification in
      notification.userInfo?[AVAudioSessionInterruptionTypeKey] as? UInt
        == AVAudioSession.InterruptionType.began.rawValue
    }
  }

  /// Finishes the dictation when the notification comes.
  private func observe(
    _ name: Notification.Name, object: AnyObject? = nil,
    when isRelevant: @escaping @Sendable (Notification) -> Bool = { _ in true }
  ) {
    let session = sessionID
    observers.append(
      NotificationCenter.default.addObserver(forName: name, object: object, queue: nil) {
        [weak self] notification in
        guard isRelevant(notification) else { return }
        Task { @MainActor [weak self] in
          guard let self, sessionID == session else { return }
          finish()
        }
      })
  }

  private static func requestMicrophonePermission() async -> Bool {
    switch AVAudioApplication.shared.recordPermission {
    case .granted:
      return true
    case .denied:
      return false
    case .undetermined:
      return await AVAudioApplication.requestRecordPermission()
    @unknown default:
      return false
    }
  }

  private static func mergedContextualStrings(_ extra: [String]) -> [String] {
    var seen = Set<String>()
    var result: [String] = []
    for term in defaultTechnicalTerms + extra {
      let trimmed = term.trimmingCharacters(in: .whitespacesAndNewlines)
      guard !trimmed.isEmpty, seen.insert(trimmed).inserted else { continue }
      result.append(trimmed)
    }
    return result
  }
}

private enum DictationError: LocalizedError {
  case noLanguage
  case noModel
  case noMicrophone

  var errorDescription: String? {
    switch self {
    case .noLanguage: "This device has no speech recognition for your language."
    case .noModel: "The speech model is not ready. Try again later."
    case .noMicrophone: "No microphone input is available."
    }
  }
}

/// The one owner of the shared audio session for dictation. Every activation, deactivation, and
/// engine start or stop runs on one serial queue, in the order the app asks for them. So the slow
/// activation never blocks the main thread, and a late deactivation never switches off a newer
/// dictation.
private final class DictationAudioSession: @unchecked Sendable {
  static let shared = DictationAudioSession()

  private let queue = DispatchQueue(label: "rekku.dictation.audio-session", qos: .userInitiated)
  /// The capture whose engine runs. Read and change it only on `queue`.
  private var runningCapture: AudioCapture?

  private init() {}

  /// Activates the session and starts the engine of `capture`. Returns when audio flows.
  func start(
    _ capture: AudioCapture,
    onLevel: @escaping @Sendable (Float) -> Void
  ) async throws {
    try await withCheckedThrowingContinuation {
      (continuation: CheckedContinuation<Void, any Error>) in
      queue.async {
        do {
          try self.startOnQueue(capture, onLevel: onLevel)
          continuation.resume()
        } catch {
          continuation.resume(throwing: error)
        }
      }
    }
  }

  /// Ends the audio of `capture` at once, then stops its engine and deactivates the session on
  /// the queue. Safe to call more than once.
  func stop(_ capture: AudioCapture) {
    capture.endAudio()
    queue.async {
      guard self.runningCapture === capture else { return }
      self.runningCapture = nil
      capture.stopEngine()
      self.deactivate()
    }
  }

  private func startOnQueue(
    _ capture: AudioCapture,
    onLevel: @escaping @Sendable (Float) -> Void
  ) throws {
    // A stop came while this start waited in the queue. Skip the activation, so the other app's
    // audio is not interrupted for nothing.
    guard !capture.hasEnded else { throw CancellationError() }

    let session = AVAudioSession.sharedInstance()
    do {
      try session.setCategory(.record, mode: .measurement, options: [.allowBluetoothHFP])
      try session.setActive(true)
      try capture.startEngine(onLevel: onLevel)
    } catch {
      deactivate()
      throw error
    }
    runningCapture = capture
  }

  private func deactivate() {
    do {
      try AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
      logger.info("Deactivated the audio session.")
    } catch {
      logger.error(
        "Could not deactivate the audio session: \(error.localizedDescription, privacy: .public)")
    }
  }
}

/// Owns `AVAudioEngine` and the input tap, and converts the audio to the format of the recognizer.
/// `DictationAudioSession` starts and stops the engine on its queue. The tap runs on an audio
/// thread and never hops onto `@MainActor`.
private final class AudioCapture: @unchecked Sendable {
  let engine = AVAudioEngine()
  private let format: AVAudioFormat
  private let inputs: AsyncStream<AnalyzerInput>.Continuation
  /// Guards the properties below.
  private let lock = NSLock()
  private var converter: AVAudioConverter?
  private var audioEnded = false
  private var lastLevelTime: CFAbsoluteTime = 0

  init(format: AVAudioFormat, inputs: AsyncStream<AnalyzerInput>.Continuation) {
    self.format = format
    self.inputs = inputs
  }

  var hasEnded: Bool {
    lock.withLock { audioEnded }
  }

  /// Stops feeding the recognizer. Safe on any thread and safe to call more than once.
  func endAudio() {
    lock.withLock {
      guard !audioEnded else { return }
      audioEnded = true
      feed(nil)
      inputs.finish()
    }
  }

  /// Call only on the queue of `DictationAudioSession`, with the session active.
  func startEngine(onLevel: @escaping @Sendable (Float) -> Void) throws {
    let inputNode = engine.inputNode
    let inputFormat = inputNode.outputFormat(forBus: 0)
    guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0,
      let converter = AVAudioConverter(from: inputFormat, to: format)
    else {
      throw DictationError.noMicrophone
    }
    lock.withLock { self.converter = converter }

    inputNode.removeTap(onBus: 0)
    inputNode.installTap(onBus: 0, bufferSize: 1024, format: inputFormat) {
      [weak self] buffer, _ in
      self?.handleBuffer(buffer, onLevel: onLevel)
    }

    engine.prepare()
    do {
      try engine.start()
    } catch {
      inputNode.removeTap(onBus: 0)
      throw error
    }
  }

  /// Call only on the queue of `DictationAudioSession`.
  func stopEngine() {
    engine.inputNode.removeTap(onBus: 0)
    engine.stop()
  }

  private func handleBuffer(
    _ buffer: AVAudioPCMBuffer,
    onLevel: @escaping @Sendable (Float) -> Void
  ) {
    let now = CFAbsoluteTimeGetCurrent()
    let shouldReport = lock.withLock { () -> Bool in
      guard !audioEnded else { return false }
      feed(buffer)
      guard now - lastLevelTime >= 0.05 else { return false }
      lastLevelTime = now
      return true
    }
    guard shouldReport else { return }

    let level = Self.normalizedLevel(from: buffer)
    onLevel(level)
  }

  /// Converts `buffer` and gives it to the recognizer. `nil` means the end: then the converter gives
  /// the audio that it still holds. Call it with the lock held.
  private func feed(_ buffer: AVAudioPCMBuffer?) {
    guard let converter else { return }
    let ratio = format.sampleRate / converter.inputFormat.sampleRate
    let frames = Double(buffer?.frameLength ?? 1024) * ratio
    // The extra space is for frames that the converter kept from the buffer before.
    guard
      let output = AVAudioPCMBuffer(
        pcmFormat: format, frameCapacity: AVAudioFrameCount(frames) + 64)
    else { return }
    let isEnd = buffer == nil
    nonisolated(unsafe) var next = buffer
    var error: NSError?
    let status = converter.convert(to: output, error: &error) { _, inputStatus in
      guard let input = next else {
        inputStatus.pointee = isEnd ? .endOfStream : .noDataNow
        return nil
      }
      next = nil
      inputStatus.pointee = .haveData
      return input
    }
    if status == .error {
      logger.error(
        "Could not convert the audio: \(error?.localizedDescription ?? "", privacy: .public)")
    } else if output.frameLength > 0 {
      inputs.yield(AnalyzerInput(buffer: output))
    }
  }

  private static func normalizedLevel(from buffer: AVAudioPCMBuffer) -> Float {
    guard let channelData = buffer.floatChannelData?[0], buffer.frameLength > 0 else {
      return 0
    }
    let frameCount = Int(buffer.frameLength)
    var sum: Float = 0
    for index in 0..<frameCount {
      let sample = channelData[index]
      sum += sample * sample
    }
    let rms = sqrt(sum / Float(frameCount))
    let db = 20 * log10(max(rms, 1e-5))
    return max(0, min(1, (db + 50) / 50))
  }
}
