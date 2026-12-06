package tv.muncher.core.api

/** One Server-Sent Event: its name (`message` when none was given) and its data lines joined. */
data class SseEvent(val event: String, val data: String)

/**
 * Reads a `text/event-stream` line by line: `event:` names the event, `data:` lines add to its
 * data, a blank line ends it. Comment lines (`:`), `id:` and `retry:` are skipped.
 */
class SseParser {
    private var event = ""
    private val data = StringBuilder()
    private var hasData = false

    /** One line without its line break; returns the event a blank line finished, if any. */
    fun line(line: String): SseEvent? {
        if (line.isEmpty()) {
            val out = if (hasData) SseEvent(event.ifEmpty { "message" }, data.toString()) else null
            event = ""
            data.setLength(0)
            hasData = false
            return out
        }
        if (line.startsWith(":")) return null
        val colon = line.indexOf(':')
        val field = if (colon < 0) line else line.substring(0, colon)
        var value = if (colon < 0) "" else line.substring(colon + 1)
        if (value.startsWith(" ")) value = value.substring(1)
        when (field) {
            "event" -> event = value
            "data" -> {
                if (hasData) data.append('\n')
                data.append(value)
                hasData = true
            }
        }
        return null
    }
}

/** The announcement an `announcement` event carries, or null for any other event. */
fun SseEvent.announcement(): Announcement? {
    if (event != "announcement") return null
    return runCatching { MuncherClient.json.decodeFromString(Announcement.serializer(), data) }.getOrNull()
        ?.takeIf { it.title.isNotEmpty() || !it.body.isNullOrEmpty() }
}
