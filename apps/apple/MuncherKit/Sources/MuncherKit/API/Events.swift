import Foundation

/// One Server-Sent Event from `GET /api/v1/events`: its name (`message` when it has none) and
/// its data lines joined.
public struct ServerEvent: Sendable, Equatable {
    public var type: String
    public var data: String
    public init(type: String, data: String) { self.type = type; self.data = data }
}

/// An admin's message to the people watching (`announcement`): it comes only while a play is open.
public struct Announcement: Codable, Sendable, Equatable, Identifiable {
    public var id = ""
    public var title = ""
    public var body = ""
    public init(id: String, title: String, body: String = "") {
        self.id = id; self.title = title; self.body = body
    }
    public init(from d: Decoder) throws {
        let c = try d.container(keyedBy: CodingKeys.self)
        id = try c.get(.id, "")
        title = try c.get(.title, "")
        body = try c.get(.body, "")
    }

    /// The announcement an event carries, or nil for other events and unreadable data.
    public static func from(_ event: ServerEvent) -> Announcement? {
        guard event.type == "announcement",
              let a = try? JSONDecoder().decode(Announcement.self, from: Data(event.data.utf8)),
              !a.title.isEmpty || !a.body.isEmpty else { return nil }
        return a
    }
}

/// Reads an event stream line by line: `event:` names the event, `data:` lines add to it, a
/// blank line ends it, lines starting with `:` are comments. Other fields (`id:`, `retry:`)
/// are ignored. Feed it whole lines without their line break.
public struct EventStreamParser: Sendable {
    private var type = ""
    private var data: [String] = []

    public init() {}

    /// The event a blank line completes, else nil.
    public mutating func feed(_ line: String) -> ServerEvent? {
        if line.isEmpty {
            defer { type = ""; data = [] }
            guard !data.isEmpty else { return nil }
            return ServerEvent(type: type.isEmpty ? "message" : type, data: data.joined(separator: "\n"))
        }
        if line.hasPrefix(":") { return nil }
        let field: Substring, value: Substring
        if let colon = line.firstIndex(of: ":") {
            field = line[..<colon]
            var v = line[line.index(after: colon)...]
            if v.hasPrefix(" ") { v = v.dropFirst() }
            value = v
        } else {
            field = Substring(line)
            value = ""
        }
        switch field {
        case "event": type = String(value)
        case "data": data.append(String(value))
        default: break
        }
        return nil
    }
}

/// Cuts a byte stream into lines, keeping blank ones (the event stream needs them; Foundation's
/// `lines` drops them). Ends lines at `\n`, without a `\r` before it.
public struct LineSplitter: Sendable {
    private var buffer: [UInt8] = []

    public init() {}

    /// The line this byte completes, else nil.
    public mutating func feed(_ byte: UInt8) -> String? {
        guard byte == 0x0A else {
            buffer.append(byte)
            return nil
        }
        if buffer.last == 0x0D { buffer.removeLast() }
        defer { buffer.removeAll(keepingCapacity: true) }
        return String(decoding: buffer, as: UTF8.self)
    }
}
