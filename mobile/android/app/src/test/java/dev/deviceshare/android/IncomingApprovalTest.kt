package dev.deviceshare.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test

class IncomingApprovalTest {
    private fun rows(vararg ids: String?) =
        readableRows(ids.size, 2, { it: String -> it }) { i -> requireNotNull(ids[i]) }

    @Test
    fun oneBadRequestDoesNotHideTheOthers() {
        assertEquals(listOf("a", "b"), rows(null, "a", "a", "b"))
    }

    @Test
    fun moreThanTheLimitShowsTheFirst() {
        assertEquals(listOf("a", "b"), rows("a", "b", "c"))
    }

    @Test
    fun nothingReadableIsNotAnEmptyList() {
        assertEquals(emptyList<String>(), rows())
        assertThrows(IllegalArgumentException::class.java) { rows(null) }
    }
}
