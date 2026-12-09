import { readFileSync, readdirSync } from "node:fs";
import { expect, it } from "vitest";
import {
	decodeFileFrame,
	encodeFileFrame,
	parseFileJSON,
	stringifyFileJSON,
} from "./file-wire";
import { hidForCode, inputFrame } from "./input";
import {
	ClipboardAssembler,
	clipboardFrames,
	decodeMeta,
	qualityFrame,
} from "./meta";

const dir = new URL("../../../mobile/test/fixtures/", import.meta.url);
const read = (name: string) => readFileSync(new URL(name, dir));

it("re-encodes all Go file JSON fixtures byte for byte", () => {
	for (const file of readdirSync(new URL("files/", dir)).filter((name) =>
		name.endsWith(".json"),
	)) {
		const json = read(`files/${file}`).toString();
		expect(stringifyFileJSON(parseFileJSON(json)), file).toBe(json);
	}
	for (const file of ["files/chunk.bin", "files/json_fragment.bin"]) {
		const bytes = Uint8Array.from(read(file));
		const frame = decodeFileFrame(bytes);
		expect(encodeFileFrame(frame), file).toEqual(bytes);
	}
	expect(() => decodeFileFrame(Uint8Array.of(1))).toThrow();
});

it("decodes mobile meta fixtures and preserves Go byte order", () => {
	expect(decodeMeta(read("meta/accessibility-granted.bin"))).toEqual({
		type: "accessibility",
		allowed: true,
	});
	expect(decodeMeta(read("meta/accessibility-denied.bin"))).toEqual({
		type: "accessibility",
		allowed: false,
	});
	expect([...qualityFrame(8_000_000, 60)]).toEqual([
		0x71, 0, 122, 18, 0, 0, 60,
	]);
	expect(decodeMeta(Uint8Array.of(0x61, 3))).toBeUndefined();
});

it("reassembles clipboard text across Go's 16 KiB chunk boundary", () => {
	const text = `${"a".repeat(16383)}你好`;
	const frames = clipboardFrames(0x01020304, text);
	expect([...frames[0].subarray(0, 6)]).toEqual([0x78, 1, 2, 3, 4, 0]);
	expect(frames[0].length).toBe(16384 + 6);
	const receiver = new ClipboardAssembler();
	expect(receiver.receive(frames[0])).toBeUndefined();
	expect(receiver.receive(frames[1])).toBe(text);
	expect(receiver.receive(clipboardFrames(2, "")[0])).toBe("");
	expect(() => clipboardFrames(3, "a".repeat(1048577))).toThrow();
});

it("encodes input and covers the HID usages in Go's macOS table", () => {
	expect([...inputFrame({ type: "move", x: 0.25, y: 0.75 })]).toEqual([
		1, 0, 0, 128, 62, 0, 0, 64, 63,
	]);
	expect([
		...inputFrame({
			type: "button",
			x: 0.25,
			y: 0.75,
			button: 2,
			down: true,
			mods: 5,
		}),
	]).toEqual([2, 0, 0, 128, 62, 0, 0, 64, 63, 2, 1, 5]);
	expect([
		...inputFrame({ type: "key", hid: 0xe7, down: true, mods: 8 }),
	]).toEqual([3, 0xe7, 0, 1, 8]);
	expect([...inputFrame({ type: "wheel", dx: -2, dy: 4, mods: 0 })]).toEqual([
		4, 0, 0, 0, 192, 0, 0, 128, 64, 0,
	]);
	const table = readFileSync(
		new URL("../../../internal/core/input/keymap_darwin_table.go", import.meta.url),
		"utf8",
	);
	const goUsages = [...table.matchAll(/(0x[0-9a-f]+): 0x/gi)].map((match) =>
		Number(match[1]),
	);
	expect(
		goUsages.filter((usage) => !Object.values(hidForCode).includes(usage)),
	).toEqual([]);
	expect(hidForCode).toMatchObject({
		KeyA: 4,
		KeyZ: 29,
		Digit0: 39,
		Enter: 40,
		Escape: 41,
		ArrowLeft: 80,
		MetaRight: 231,
		IntlBackslash: 100,
	});
});
