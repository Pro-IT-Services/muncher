package tv.muncher.core

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import tv.muncher.core.api.SseEvent
import tv.muncher.core.api.SseParser
import tv.muncher.core.api.announcement

class SseTest {
    private fun parse(text: String): List<SseEvent> {
        val p = SseParser()
        return text.split("\n").mapNotNull { p.line(it.removeSuffix("\r")) }
    }

    @Test fun eventsEndAtABlankLine() {
        val got = parse(": keep-alive\n\nevent: hello\ndata: {}\n\nevent: announcement\ndata: {\"id\":\"n1\",\"title\":\"Maintenance\",\n" +
            "data: \"body\":\"Tonight at 22:00\"}\nid: 7\n\ndata:plain\n\nevent: half")
        assertEquals(listOf("hello", "announcement", "message"), got.map { it.event })
        assertEquals("{\"id\":\"n1\",\"title\":\"Maintenance\",\n\"body\":\"Tonight at 22:00\"}", got[1].data)
        assertEquals("plain", got[2].data)
    }

    @Test fun crlfLinesWork() {
        val got = parse("event: announcement\r\ndata: {\"title\":\"Hi\"}\r\n\r\n")
        assertEquals("Hi", got.single().announcement()?.title)
    }

    @Test fun announcementsOnly() {
        val a = SseEvent("announcement", """{"id":"n1","title":"Maintenance","body":"Tonight"}""").announcement()
        assertEquals("Maintenance", a?.title)
        assertEquals("Tonight", a?.body)
        assertNull(SseEvent("hello", """{"title":"x"}""").announcement())
        assertNull(SseEvent("announcement", "not json").announcement())
    }
}
