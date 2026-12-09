import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import {
	decodeAuthResult,
	deviceCode,
	fromBase64,
	passwordFrame,
	publicKey,
	toBase64,
	verifyAnswer,
	verifyRemoteAnswer,
	viewerClaim,
} from "./auth";

const fixture = (path: string): Record<string, string> =>
	JSON.parse(readFileSync(new URL(path, import.meta.url), "utf8"));
const vector = fixture("../../../internal/core/session/testdata/auth-v2.json");
const pairing = fixture("../../../mobile/test/fixtures/pairing/values.json");

describe("Go authentication v2 fixtures", () => {
	it("verifies both SDP paths and checks the device code", () => {
		const { offer, answer, hostKey, hostSig, code } = vector;
		expect(verifyAnswer(offer, answer, hostKey, hostSig)).toBe(hostKey);
		expect(toBase64(publicKey(fromBase64(vector.seed)))).toBe(hostKey);
		expect(toBase64(publicKey(fromBase64(pairing.hostSeed)))).toBe(
			pairing.hostKey,
		);
		expect(deviceCode(hostKey)).toBe(code);
		const signed = `${answer}a=x-godesk-host-key:${hostKey}\r\na=x-godesk-host-sig:${hostSig}\r\n`;
		expect(verifyRemoteAnswer(offer, signed, code)).toEqual({
			answer,
			key: hostKey,
		});
		expect(() => verifyRemoteAnswer(offer, signed, "GD-AAAAAAAAAAAA")).toThrow(
			"设备码",
		);
		expect(() =>
			verifyRemoteAnswer(offer, `${signed}a=setup:active\r\n`, code),
		).toThrow("签名");
		expect(() => verifyAnswer(`${offer} `, answer, hostKey, hostSig)).toThrow(
			"签名",
		);
		expect(() => verifyAnswer(offer, answer, `${hostKey}=`, hostSig)).toThrow(
			"签名",
		);
	});

	it("matches the proof bytes and rejects malformed results", () => {
		const frame = passwordFrame(vector.password, vector.offer, vector.answer);
		expect(frame[0]).toBe(0x41);
		expect(toBase64(frame.subarray(1))).toBe(vector.proof);
		expect(decodeAuthResult(Uint8Array.of(0x52, 0))).toEqual({ ok: true });
		expect(decodeAuthResult(Uint8Array.of(0x52, 1))).toEqual({
			ok: false,
			error: "密码错误",
		});
		expect(decodeAuthResult(Uint8Array.of(0x52, 2, 0, 0, 0, 30))).toEqual({
			ok: false,
			error: "对方因多次密码错误暂停了连接，请 30 秒后再试",
		});
		expect(
			decodeAuthResult(Uint8Array.of(0x52, 2, 0, 0, 0, 0)),
		).toBeUndefined();
	});

	it("matches the Go-derived viewer claim and scopes it to the host", () => {
		const seed = fromBase64(vector.seed);
		const claim = viewerClaim(
			seed,
			vector.hostKey,
			vector.offer,
			vector.answer,
		);
		expect(toBase64(claim)).toBe(vector.viewerClaim);
		expect(
			viewerClaim(seed, pairing.hostKey, vector.offer, vector.answer),
		).not.toEqual(claim);
	});
});
