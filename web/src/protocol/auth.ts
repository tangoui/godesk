import { etc, getPublicKey, sign, verify } from "@noble/ed25519";
import { hkdf } from "@noble/hashes/hkdf";
import { hmac } from "@noble/hashes/hmac";
import { sha256, sha512 } from "@noble/hashes/sha2";
import { combine, utf8, view } from "./bytes";

etc.sha512Sync = (...parts) => sha512(combine(...parts));
export const publicKey = getPublicKey;

export function toBase64(bytes: Uint8Array): string {
	return btoa(String.fromCharCode(...bytes))
		.replace(/=+$/, "")
		.replace(/\+/g, "-")
		.replace(/\//g, "_");
}

export function fromBase64(encoded: string): Uint8Array<ArrayBuffer> {
	if (!/^[A-Za-z0-9_-]+$/.test(encoded)) throw new Error("无效的身份数据");
	const bytes = Uint8Array.from(
		atob(encoded.replace(/-/g, "+").replace(/_/g, "/")),
		(char) => char.charCodeAt(0),
	);
	if (toBase64(bytes) !== encoded) throw new Error("无效的身份数据");
	return bytes;
}

export const normalizeCode = (value: string) => value.trim().toUpperCase();
export const validCode = (value: string) =>
	/^KD-[A-Z2-7]{12}$/.test(normalizeCode(value));

export function deviceCode(hostKey: string): string {
	const key = fromBase64(hostKey);
	if (key.length !== 32) throw new Error("对方的身份公钥无效");
	const deviceID = toBase64(
		sha256(combine(utf8.encode("kkdesk desktop id v1\0"), key)).subarray(0, 16),
	);
	const digest = sha256(utf8.encode(deviceID));
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
	let code = "KD-";
	for (let index = 0; index < 12; index++) {
		const bit = index * 5;
		const byte = bit >> 3;
		code +=
			alphabet[
				((digest[byte] * 256 + digest[byte + 1]) >> (11 - (bit & 7))) & 31
			];
	}
	return code;
}

function sized(value: string): Uint8Array<ArrayBuffer> {
	const bytes = utf8.encode(value);
	const length = new Uint8Array(4);
	view(length).setUint32(0, bytes.length);
	return combine(length, bytes);
}

export function verifyAnswer(
	offer: string,
	answer: string,
	key: string,
	signature: string,
): string {
	try {
		const message = combine(
			utf8.encode("kkdesk host answer v2\0"),
			sized(offer),
			sized(answer),
		);
		if (
			verify(fromBase64(signature), message, fromBase64(key), { zip215: false })
		)
			return key;
	} catch {
		// Malformed keys and signatures are equivalent to a failed verification.
	}
	throw new Error("对方的身份签名无效，已断开");
}

function strip(sdp: string, attribute: string): [string, string] {
	const match = sdp.match(new RegExp(`^${attribute}([^\\r\\n]+)\\r\\n`, "m"));
	if (!match || match.index === undefined) return [sdp, ""];
	return [
		sdp.slice(0, match.index) + sdp.slice(match.index + match[0].length),
		match[1],
	];
}

export function verifyRemoteAnswer(
	offer: string,
	signedAnswer: string,
	code: string,
) {
	const [withoutSignature, signature] = strip(
		signedAnswer,
		"a=x-kkdesk-host-sig:",
	);
	const [answer, key] = strip(withoutSignature, "a=x-kkdesk-host-key:");
	verifyAnswer(offer, answer, key, signature);
	if (deviceCode(key) !== normalizeCode(code))
		throw new Error("对方身份与设备码不符，已断开");
	return { answer, key };
}

function transcript(offer: string, answer: string) {
	return combine(sha256(utf8.encode(offer)), sha256(utf8.encode(answer)));
}

export function passwordFrame(
	password: string,
	offer: string,
	answer: string,
): Uint8Array<ArrayBuffer> {
	const proof = hmac(
		sha256,
		utf8.encode(password),
		combine(utf8.encode("kkdesk password v2\0"), transcript(offer, answer)),
	);
	return combine(Uint8Array.of(0x41), proof);
}

export function viewerClaim(
	seed: Uint8Array,
	key: string,
	offer: string,
	answer: string,
): Uint8Array<ArrayBuffer> {
	const derived = hkdf(
		sha256,
		seed,
		undefined,
		utf8.encode(`kkdesk viewer key v1\0${key}`),
		32,
	);
	try {
		const message = combine(
			utf8.encode("kkdesk viewer identity v1\0"),
			transcript(offer, answer),
		);
		return combine(
			Uint8Array.of(0x49),
			publicKey(derived),
			sign(message, derived),
		);
	} finally {
		derived.fill(0);
	}
}

export function decodeAuthResult(
	frame: Uint8Array,
): { ok: true } | { ok: false; error: string } | undefined {
	if (frame[0] !== 0x52) return;
	if (frame.length === 2 && frame[1] === 0) return { ok: true };
	if (frame.length === 2 && frame[1] === 1)
		return { ok: false, error: "密码错误" };
	if (frame.length === 6 && frame[1] === 2) {
		const seconds = view(frame).getUint32(2);
		if (seconds > 0)
			return {
				ok: false,
				error: `对方因多次密码错误暂停了连接，请 ${seconds} 秒后再试`,
			};
	}
}
