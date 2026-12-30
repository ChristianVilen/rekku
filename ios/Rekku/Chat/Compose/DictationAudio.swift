import AVFoundation
import Foundation
import Speech
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "dictation")

/// The one owner of the shared audio session for dictation. Every activation, deactivation, and
/// engine start or stop runs on one serial queue, in the order the app asks for them. So the slow
/// activation never blocks the main thread, and a late deactivation never switches off a newer
/// dictation.
final class DictationAudioSession: @unchecked Sendable {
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
final class AudioCapture: @unchecked Sendable {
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
