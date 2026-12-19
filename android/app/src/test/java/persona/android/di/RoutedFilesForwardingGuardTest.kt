package persona.android.di

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewTargetSpec
import persona.core.contracts.GroupKeys
import persona.core.contracts.api.*
import java.io.File
import java.io.InputStream
import java.io.OutputStream
import java.lang.reflect.Modifier

/**
 * Guard ensuring [routedFiles] and [SessionFiles.inGroup] explicitly override every method of [SessionFiles]
 * (including methods with Kotlin default implementations), preventing silent fallback to "unsupported".
 */
class RoutedFilesForwardingGuardTest {
    private fun interfaceMethodSignatures(iface: Class<*>): Set<String> =
        iface.declaredMethods
            .filterNot { it.isSynthetic || it.isBridge || Modifier.isStatic(it.modifiers) }
            .map { method -> "${method.name}(${method.parameterTypes.joinToString(",") { it.name }})" }
            .toSet()

    private fun declaredOverrideSignatures(instance: Any): Set<String> =
        instance.javaClass.declaredMethods
            .filterNot { it.isSynthetic || it.isBridge || Modifier.isStatic(it.modifiers) }
            .map { method -> "${method.name}(${method.parameterTypes.joinToString(",") { it.name }})" }
            .toSet()

    @Test fun routedFilesExplicitlyOverridesEverySessionFilesMethod() {
        val routed = routedFiles { null }
        val required = interfaceMethodSignatures(SessionFiles::class.java)
        val declared = declaredOverrideSignatures(routed)
        val missing = (required - declared).sorted()
        assertTrue(
            "routedFiles is missing explicit overrides for SessionFiles methods: $missing",
            missing.isEmpty(),
        )
    }

    @Test fun sessionFilesInGroupExplicitlyOverridesEverySessionFilesMethod() {
        val stub = RecordingSessionFiles()
        val wrapped = stub.inGroup(GroupNames("g12345678"))
        val required = interfaceMethodSignatures(SessionFiles::class.java)
        val declared = declaredOverrideSignatures(wrapped)
        val missing = (required - declared).sorted()
        assertTrue(
            "SessionFiles.inGroup is missing explicit overrides for SessionFiles methods: $missing",
            missing.isEmpty(),
        )
    }

    @Test fun routedAndGroupedFilesForwardGitWritesWithStrippedMachineId() = runBlocking {
        val secondary = RecordingSessionFiles()
        val names = GroupNames("g12345678")
        val grouped = secondary.inGroup(names)
        val routed = routedFiles { machineId ->
            if (GroupKeys.namespaceOf(machineId) == names.namespace) grouped else null
        }
        val namespaced = "mac~g12345678"

        assertTrue(routed.writesGit(namespaced))
        val _ = routed.branches(namespaced, "/repo")
        val _ = routed.pullRequest(namespaced, "/repo")
        val _ = routed.stage(namespaced, "/repo", listOf("a.kt"), unstage = true)
        val _ = routed.commit(namespaced, "/repo", "msg")
        val _ = routed.push(namespaced, "/repo", setUpstream = true)
        val _ = routed.switchBranch(namespaced, "/repo", "feat/x", create = true, from = "main")
        val _ = routed.stash(namespaced, "/repo", SessionGitStashRequest(SessionGitStashOp.LIST))
        val _ = routed.createPullRequest(namespaced, "/repo", SessionGitPrCreateRequest("PR"))
        val _ = routed.mergePullRequest(namespaced, "/repo", SessionGitPrMergeRequest(5, SessionGitMergeMethod.SQUASH))

        assertEquals(
            listOf(
                "writesGit:mac",
                "branches:mac:/repo",
                "pullRequest:mac:/repo",
                "stage:mac:/repo:a.kt:true",
                "commit:mac:/repo:msg",
                "push:mac:/repo:true",
                "switchBranch:mac:/repo:feat/x:true:main",
                "stash:mac:/repo:list",
                "createPullRequest:mac:/repo:PR",
                "mergePullRequest:mac:/repo:5:squash",
            ),
            secondary.calls,
        )
    }

    private class RecordingSessionFiles : SessionFiles {
        val calls = mutableListOf<String>()
        override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
        override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
        override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(true, root = cwd, branch = "main")
        override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff(path)
        override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
        override suspend fun show(machineId: String, cwd: String, hash: String) = SessionGitShow(SessionGitCommit(hash))
        override fun writesGit(machineId: String): Boolean {
            calls += "writesGit:$machineId"
            return true
        }
        override suspend fun branches(machineId: String, cwd: String): SessionGitBranches {
            calls += "branches:$machineId:$cwd"
            return SessionGitBranches()
        }
        override suspend fun pullRequest(machineId: String, cwd: String): SessionGitPullRequestAnswer {
            calls += "pullRequest:$machineId:$cwd"
            return SessionGitPullRequestAnswer()
        }
        override suspend fun stage(machineId: String, cwd: String, paths: List<String>, unstage: Boolean): SessionGitWriteResult {
            calls += "stage:$machineId:$cwd:${paths.joinToString(",")}:$unstage"
            return SessionGitWriteResult()
        }
        override suspend fun commit(machineId: String, cwd: String, message: String): SessionGitWriteResult {
            calls += "commit:$machineId:$cwd:$message"
            return SessionGitWriteResult()
        }
        override suspend fun push(machineId: String, cwd: String, setUpstream: Boolean): SessionGitWriteResult {
            calls += "push:$machineId:$cwd:$setUpstream"
            return SessionGitWriteResult()
        }
        override suspend fun switchBranch(machineId: String, cwd: String, branch: String, create: Boolean, from: String?): SessionGitWriteResult {
            calls += "switchBranch:$machineId:$cwd:$branch:$create:$from"
            return SessionGitWriteResult()
        }
        override suspend fun stash(machineId: String, cwd: String, request: SessionGitStashRequest): SessionGitWriteResult {
            calls += "stash:$machineId:$cwd:${request.op.wire}"
            return SessionGitWriteResult()
        }
        override suspend fun createPullRequest(machineId: String, cwd: String, request: SessionGitPrCreateRequest): SessionGitPullRequestAnswer {
            calls += "createPullRequest:$machineId:$cwd:${request.title}"
            return SessionGitPullRequestAnswer()
        }
        override suspend fun mergePullRequest(machineId: String, cwd: String, request: SessionGitPrMergeRequest): SessionGitPullRequestAnswer {
            calls += "mergePullRequest:$machineId:$cwd:${request.number}:${request.method?.wire}"
            return SessionGitPullRequestAnswer()
        }
        override suspend fun review(machineId: String, cwd: String, target: GitReviewTargetSpec) = GitReview()
        override suspend fun download(machineId: String, cwd: String, path: String, into: File) = 0L
        override suspend fun download(machineId: String, cwd: String, path: String, into: OutputStream, onProgress: (Long, Long) -> Unit) = 0L
        override suspend fun upload(machineId: String, cwd: String, directory: String, name: String, contentLength: Long, openInput: () -> InputStream, conflict: SessionMoveConflictPolicy?, onProgress: (Long, Long) -> Unit) = SessionUploadedFile(directory)
    }
}
