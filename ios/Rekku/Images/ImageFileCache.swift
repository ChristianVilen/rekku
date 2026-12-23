import Foundation
import RekkuProtocol

/// The image files on this device, in a folder that the system can also empty. The content of an ID
/// never changes, so a file is never too old. The files that nobody used for the longest time go
/// when the folder becomes too large.
actor ImageFileCache {
  private let folder: URL

  private static let maxBytes = 100 * 1024 * 1024

  init(folder: URL = .cachesDirectory.appending(path: "ChatImages", directoryHint: .isDirectory)) {
    self.folder = folder
  }

  func file(of image: ImageID) -> Data? {
    guard var url = url(of: image), let file = try? Data(contentsOf: url) else { return nil }
    var used = URLResourceValues()
    used.contentModificationDate = .now
    try? url.setResourceValues(used)
    return file
  }

  func store(_ file: Data, as image: ImageID) {
    guard let url = url(of: image) else { return }
    try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
    try? file.write(to: url, options: .atomic)
    removeOldFiles()
  }

  func removeAll() {
    try? FileManager.default.removeItem(at: folder)
  }

  /// The ID comes from the server, so it must not be a path to another place.
  private func url(of image: ImageID) -> URL? {
    let name = image.rawValue
    guard !name.isEmpty, name.allSatisfy(\.isHexDigit) else { return nil }
    return folder.appending(path: name, directoryHint: .notDirectory)
  }

  private func removeOldFiles() {
    let keys: Set<URLResourceKey> = [.fileSizeKey, .contentModificationDateKey]
    let urls =
      (try? FileManager.default.contentsOfDirectory(
        at: folder, includingPropertiesForKeys: Array(keys))) ?? []
    var files = urls.compactMap { url -> (url: URL, bytes: Int, used: Date)? in
      guard let values = try? url.resourceValues(forKeys: keys) else { return nil }
      return (url, values.fileSize ?? 0, values.contentModificationDate ?? .distantPast)
    }
    var total = files.reduce(0) { $0 + $1.bytes }
    guard total > Self.maxBytes else { return }
    files.sort { $0.used < $1.used }
    for file in files {
      guard total > Self.maxBytes else { return }
      try? FileManager.default.removeItem(at: file.url)
      total -= file.bytes
    }
  }
}
