package persona.feature.agents.compareruns

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import persona.core.contracts.Session
import persona.core.domain.compareruns.COMPARE_MAX_GROUPS
import persona.core.domain.compareruns.CompareGroup
import persona.core.domain.compareruns.CompareRun
import persona.core.domain.compareruns.CompareRunsCodec
import persona.core.domain.compareruns.addCompareGroup
import persona.core.domain.compareruns.groupOfSession
import persona.core.domain.compareruns.updateCompareRun

private val Context.compareRunsPreferences by preferencesDataStore("compare_runs")

/** Hub-scoped persistence for Compare Runs groups (ids/branches/paths only — never prompt words or attachments). */
interface CompareGroupsStorage {
    suspend fun read(scope: String): List<CompareGroup>
    suspend fun write(scope: String, groups: List<CompareGroup>)
}

class DataStoreCompareGroupsStorage(
    private val store: DataStore<Preferences>,
) : CompareGroupsStorage {
    private fun key(scope: String) = stringPreferencesKey("$scope/compare_runs")

    override suspend fun read(scope: String): List<CompareGroup> {
        if (scope.isBlank()) return emptyList()
        val raw = store.data.first()[key(scope)]
        return CompareRunsCodec.decode(raw)
    }

    override suspend fun write(scope: String, groups: List<CompareGroup>) {
        if (scope.isBlank()) return
        store.edit { prefs ->
            val k = key(scope)
            if (groups.isEmpty()) prefs.remove(k)
            else prefs[k] = CompareRunsCodec.encode(groups)
        }
    }
}

fun defaultCompareGroupsStorage(context: Context): CompareGroupsStorage =
    DataStoreCompareGroupsStorage(context.applicationContext.compareRunsPreferences)

class InMemoryCompareGroupsStorage(
    initial: Map<String, List<CompareGroup>> = emptyMap(),
) : CompareGroupsStorage {
    private val data = LinkedHashMap<String, List<CompareGroup>>().apply {
        initial.forEach { (k, v) -> put(k, v.take(COMPARE_MAX_GROUPS)) }
    }

    override suspend fun read(scope: String): List<CompareGroup> = data[scope].orEmpty()

    override suspend fun write(scope: String, groups: List<CompareGroup>) {
        if (groups.isEmpty()) data.remove(scope) else data[scope] = groups.take(COMPARE_MAX_GROUPS)
    }
}

/**
 * Hub-scoped store of recent comparison groups (latest [COMPARE_MAX_GROUPS]).
 *
 * Updates apply synchronously in memory so immediate navigation from New Agent to `CompareRunsRoute`
 * always finds the new group without waiting on disk I/O, while writes serialize behind [writeMutex].
 */
class CompareRunsStore(
    val scope: String,
    private val storage: CompareGroupsStorage,
    private val coroutineScope: CoroutineScope,
    initialGroups: List<CompareGroup> = emptyList(),
) {
    private val writeMutex = Mutex()
    private val _groups = MutableStateFlow(initialGroups.take(COMPARE_MAX_GROUPS))
    val groups: StateFlow<List<CompareGroup>> = _groups.asStateFlow()

    private val _loaded = MutableStateFlow(scope.isBlank())
    val loaded: StateFlow<Boolean> = _loaded.asStateFlow()

    init {
        if (scope.isNotBlank()) {
            coroutineScope.launch {
                val restored = try {
                    storage.read(scope)
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    emptyList()
                }
                if (restored.isNotEmpty()) {
                    _groups.update { current ->
                        val seen = current.mapTo(HashSet()) { it.id }
                        (current + restored.filterNot { it.id in seen }).take(COMPARE_MAX_GROUPS)
                    }
                }
                _loaded.value = true
            }
        }
    }

    fun addGroup(group: CompareGroup) {
        _groups.update { current -> addCompareGroup(current, group) }
        persist()
    }

    fun updateRun(groupId: String, n: Int, patch: (CompareRun) -> CompareRun) {
        _groups.update { current -> updateCompareRun(current, groupId, n, patch) }
        persist()
    }

    fun group(groupId: String): CompareGroup? = _groups.value.firstOrNull { it.id == groupId }

    fun groupForSession(session: Session): CompareGroup? = groupOfSession(_groups.value, session)

    private fun persist() {
        if (scope.isBlank()) return
        coroutineScope.launch {
            writeMutex.withLock {
                try {
                    storage.write(scope, _groups.value)
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {
                    // Persistence is best-effort; in-memory state stays intact.
                }
            }
        }
    }
}
