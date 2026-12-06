package tv.muncher.core

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import tv.muncher.core.api.ItemDetail
import tv.muncher.core.api.SummaryCache
import java.io.IOException

class SummaryCacheTest {
    @Test fun loadsInBatchesAndOnlyOnce() = runTest {
        val calls = mutableListOf<List<String>>()
        val cache = SummaryCache { ids -> calls += ids; ids.filter { it != "gone" }.map { ItemDetail(it, "movie", title = "T$it") } }
        val ids = (1..150).map { "$it" } + "gone"
        cache.load(ids + listOf("1", null, ""))
        assertEquals(listOf(100, 51), calls.map { it.size })
        assertEquals("T150", cache["150"]?.title)
        assertNull(cache["gone"])
        val before = cache.changes.value
        cache.load(ids) // all asked already, the missing one too
        assertEquals(2, calls.size)
        assertEquals(before, cache.changes.value)
        cache.clear()
        assertNull(cache["1"])
    }

    @Test fun aFailedBatchIsAskedAgain() = runTest {
        var fail = true
        var calls = 0
        val cache = SummaryCache { ids -> calls++; if (fail) throw IOException("offline"); ids.map { ItemDetail(it, "show") } }
        cache.load(listOf("a"))
        assertNull(cache["a"])
        fail = false
        cache.load(listOf("a"))
        assertEquals("show", cache["a"]?.kind)
        assertEquals(2, calls)
    }
}
