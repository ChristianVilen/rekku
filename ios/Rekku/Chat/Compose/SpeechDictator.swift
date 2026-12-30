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
    /// It ended, but the draft can miss spoken words. Do not send the draft without the owner.
    case incomplete(String)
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
    case .idle, .finishing, .incomplete, .permissionDenied, .failed: false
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
  /// the draft, at most 1.5 seconds. When they do not come in that time, the state is `incomplete`.
  ///
  /// With `toSend`, the state is also `incomplete` when the microphone was not on yet, because the
  /// owner can have spoken already.
  func finish(toSend: Bool = false) {
    switch state {
    case .starting, .downloading:
      end(
        toSend
          ? .incomplete(
            String(localized: "The microphone was not ready yet, so nothing was sent."))
          : .idle)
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
        end(
          .incomplete(
            String(
              localized:
                "The last words did not come in time. Check the text before you send it.")))
      }
    case .idle, .finishing, .incomplete, .permissionDenied, .failed:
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

enum DictationError: LocalizedError {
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
