package persona.platform.phonetools.control

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.platform.phonetools.control.adb.AdbAuth
import persona.platform.phonetools.control.adb.AdbHosts
import persona.platform.phonetools.control.adb.AdbIdentity
import persona.platform.phonetools.control.adb.AdbMessage
import persona.platform.phonetools.control.adb.AdbPublicKey
import persona.platform.phonetools.control.adb.PairingAuth
import persona.platform.phonetools.control.adb.Spake2
import java.io.ByteArrayInputStream
import java.io.DataInputStream
import javax.crypto.AEADBadTagException

class Spake2AndPairingAuthTest {

    @Test
    fun spake2DerivedConstantsMatchHardcodedPoints() {
        assertEquals(Spake2.M, Spake2.derivePoint(Spake2.SEED_M))
        assertEquals(Spake2.N, Spake2.derivePoint(Spake2.SEED_N))
    }

    @Test
    fun pairingAuthAgreesOnKeyAndEncryptsPeerInfoRoundTrip() {
        val password = "482913-exported-tls-keying-material".toByteArray(Charsets.UTF_8)
        val clientSeed = ByteArray(64) { (it + 1).toByte() }
        val serverSeed = ByteArray(64) { (it + 77).toByte() }

        val client = PairingAuth.client(password, clientSeed)
        val server = PairingAuth.server(password, serverSeed)
        client.initCipher(server.message)
        server.initCipher(client.message)

        val payload = "persona-rsa-pubkey-payload".toByteArray(Charsets.UTF_8)
        val sealed = client.encrypt(payload)
        assertArrayEquals(payload, server.decrypt(sealed))

        val reply = "device-guid-12345".toByteArray(Charsets.UTF_8)
        val sealedReply = server.encrypt(reply)
        assertArrayEquals(reply, client.decrypt(sealedReply))
    }

    @Test(expected = AEADBadTagException::class)
    fun pairingAuthRejectsWrongPairingCode() {
        val client = PairingAuth.client("123456-key".toByteArray(), ByteArray(64) { 3 })
        val server = PairingAuth.server("654321-key".toByteArray(), ByteArray(64) { 9 })
        client.initCipher(server.message)
        server.initCipher(client.message)
        val sealed = client.encrypt("secret".toByteArray())
        val _ = server.decrypt(sealed)
    }

    @Test
    fun adbIdentityEncodes524BytePublicKeyAndSelfSignedCertAndRecoversFromPkcs8() {
        val id = AdbIdentity.generate("persona@Example Phone")
        val raw = AdbPublicKey.encode(id.publicKey)
        assertEquals(AdbPublicKey.SIZE, raw.size)
        assertTrue(id.adbPublicKey.endsWith(" persona@Example_Phone"))
        assertEquals("CN=Persona", id.certificate.subjectX500Principal.name)

        val restored = AdbIdentity.fromPkcs8(id.keyPair.private.encoded, "persona@Example Phone")
        assertEquals(id.adbPublicKey, restored.adbPublicKey)
    }

    @Test
    fun adbAuthSignsAndVerifiesTwentyByteTokenAndParsesPorts() {
        val id = AdbIdentity.generate("persona@Example")
        val token = ByteArray(AdbAuth.TOKEN_SIZE) { (it * 7 + 1).toByte() }
        val sig = AdbAuth.signToken(id, token)
        assertTrue(AdbAuth.verifyTokenSignature(id.publicKey, token, sig))

        val wrongToken = token.copyOf().also { it[0] = (it[0].toInt() xor 0xFF).toByte() }
        assertFalse(AdbAuth.verifyTokenSignature(id.publicKey, wrongToken, sig))

        assertEquals(5555, AdbAuth.resolveLoopbackTcpPort(null))
        assertEquals(5555, AdbAuth.resolveLoopbackTcpPort("0"))
        assertEquals(5555, AdbAuth.resolveLoopbackTcpPort("99999"))
        assertEquals(41234, AdbAuth.resolveLoopbackTcpPort(" 41234 "))
        assertNull(AdbAuth.parseValidPort("not-a-port"))
    }

    @Test
    fun adbMessageRoundTripAndChecksumVerification() {
        val msg = AdbMessage(AdbMessage.CNXN, AdbMessage.VERSION, AdbMessage.MAX_PAYLOAD, "host::\u0000".toByteArray())
        val encoded = msg.encode()
        val decoded = AdbMessage.read(DataInputStream(ByteArrayInputStream(encoded)), verifyChecksum = true)
        assertNotNull(decoded)
        assertEquals(AdbMessage.CNXN, decoded!!.command)
        assertEquals(AdbMessage.VERSION, decoded.arg0)
        assertEquals(AdbMessage.MAX_PAYLOAD, decoded.arg1)
        assertArrayEquals("host::\u0000".toByteArray(), decoded.data)
    }

    @Test
    fun adbHostsAllowsLoopbackAndRejectsRemoteAddresses() {
        assertNotNull(AdbHosts.loopbackSocketAddress("127.0.0.1", 5555))
        assertNotNull(AdbHosts.loopbackSocketAddress("localhost", 5555))
        assertNull(AdbHosts.loopbackSocketAddress("203.0.113.10", 5555))
        assertNull(AdbHosts.ownAddress("203.0.113.10"))
    }
}
