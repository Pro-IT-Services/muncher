package tv.muncher.core.api

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Titles' header details (logo, tagline, story, genres, scores), fetched in batches: a screen
 * asks for every title it shows at once (Home's rows, a season's episodes) and gets them in one
 * call per [MuncherClient.MAX_SUMMARIES], so moving focus shows them without waiting.
 *
 * [fetch] is [MuncherClient.summaries]; it is a parameter so tests can count the calls.
 */
class SummaryCache(private val fetch: suspend (List<String>) -> List<ItemDetail>) {
    private val lock = Any()
    private val known = HashMap<String, ItemDetail>()
    /** Asked for (loading or loaded); a title the server left out stays here, so it isn't asked again. */
    private val asked = HashSet<String>()
    private val _changes = MutableStateFlow(0)

    /** Goes up each time details arrive; read it in a composable to redraw then. */
    val changes: StateFlow<Int> = _changes.asStateFlow()

    operator fun get(id: String?): ItemDetail? = id?.let { synchronized(lock) { known[it] } }

    /** Loads the titles not yet known, in as few calls as possible. A failed batch is asked again next time. */
    suspend fun load(ids: Collection<String?>) {
        val want = synchronized(lock) { ids.filterNotNull().filter { it.isNotEmpty() && asked.add(it) } }
        for (chunk in want.chunked(MuncherClient.MAX_SUMMARIES)) {
            val got = try {
                fetch(chunk)
            } catch (e: Exception) {
                synchronized(lock) { asked.removeAll(chunk.toSet()) }
                if (e is kotlinx.coroutines.CancellationException) throw e
                continue
            }
            synchronized(lock) { got.forEach { known[it.id] = it } }
            _changes.value++
        }
    }

    /** Forget everything, for example after signing out. */
    fun clear() {
        synchronized(lock) { known.clear(); asked.clear() }
        _changes.value++
    }
}
