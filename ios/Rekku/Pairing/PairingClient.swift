import Foundation
import RekkuProtocol

/// Trades a pairing code for a device token with `POST /v1/pair`.
struct PairingClient: Sendable {
  enum Failure: LocalizedError {
    /// The server refused the code. The message comes from the server.
    case refused(String)
    case unexpectedStatus(Int)

    var errorDescription: String? {
      switch self {
      case .refused(let message): message
      case .unexpectedStatus(let status): "The server answered with HTTP status \(status)."
      }
    }
  }

  let session: URLSession

  func pair(_ link: PairingLink, deviceName: String) async throws -> PairResponse {
    guard let url = URL(string: "https://\(link.host)/v1/pair") else {
      throw URLError(.badURL)
    }
    var request = URLRequest(url: url, timeoutInterval: 20)
    request.httpMethod = "POST"
    request.setValue("application/json", forHTTPHeaderField: "Content-Type")
    request.httpBody = try JSONEncoder().encode(
      PairRequest(code: link.code, deviceName: deviceName))

    let (data, response) = try await session.data(for: request)
    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
    if status == 200 {
      return try JSONDecoder().decode(PairResponse.self, from: data)
    }
    if let error = try? JSONDecoder().decode(PairError.self, from: data) {
      throw Failure.refused(error.message)
    }
    throw Failure.unexpectedStatus(status)
  }
}
