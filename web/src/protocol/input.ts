import { view } from "./bytes";

export const hidForCode: Readonly<Record<string, number>> = Object.freeze({
	...Object.fromEntries(
		Array.from("ABCDEFGHIJKLMNOPQRSTUVWXYZ", (letter, i) => [
			`Key${letter}`,
			0x04 + i,
		]),
	),
	...Object.fromEntries(
		Array.from("1234567890", (digit, i) => [`Digit${digit}`, 0x1e + i]),
	),
	...Object.fromEntries(
		Array.from({ length: 24 }, (_, i) => [
			`F${i + 1}`,
			i < 12 ? 0x3a + i : 0x68 + i - 12,
		]),
	),
	...Object.fromEntries(
		Array.from("1234567890", (digit, i) => [`Numpad${digit}`, 0x59 + i]),
	),
	Enter: 0x28,
	Escape: 0x29,
	Backspace: 0x2a,
	Tab: 0x2b,
	Space: 0x2c,
	Minus: 0x2d,
	Equal: 0x2e,
	BracketLeft: 0x2f,
	BracketRight: 0x30,
	Backslash: 0x31,
	IntlHash: 0x32,
	Semicolon: 0x33,
	Quote: 0x34,
	Backquote: 0x35,
	Comma: 0x36,
	Period: 0x37,
	Slash: 0x38,
	CapsLock: 0x39,
	PrintScreen: 0x46,
	ScrollLock: 0x47,
	Pause: 0x48,
	Insert: 0x49,
	Home: 0x4a,
	PageUp: 0x4b,
	Delete: 0x4c,
	End: 0x4d,
	PageDown: 0x4e,
	ArrowRight: 0x4f,
	ArrowLeft: 0x50,
	ArrowDown: 0x51,
	ArrowUp: 0x52,
	NumLock: 0x53,
	NumpadDivide: 0x54,
	NumpadMultiply: 0x55,
	NumpadSubtract: 0x56,
	NumpadAdd: 0x57,
	NumpadEnter: 0x58,
	NumpadDecimal: 0x63,
	IntlBackslash: 0x64,
	ContextMenu: 0x65,
	Power: 0x66,
	NumpadEqual: 0x67,
	Open: 0x74,
	Help: 0x75,
	Select: 0x77,
	Again: 0x79,
	Undo: 0x7a,
	Cut: 0x7b,
	Copy: 0x7c,
	Paste: 0x7d,
	Find: 0x7e,
	AudioVolumeMute: 0x7f,
	AudioVolumeUp: 0x80,
	AudioVolumeDown: 0x81,
	NumpadComma: 0x85,
	IntlRo: 0x87,
	KanaMode: 0x88,
	IntlYen: 0x89,
	Convert: 0x8a,
	NonConvert: 0x8b,
	Lang1: 0x90,
	Lang2: 0x91,
	Lang3: 0x92,
	Lang4: 0x93,
	Lang5: 0x94,
	ControlLeft: 0xe0,
	ShiftLeft: 0xe1,
	AltLeft: 0xe2,
	MetaLeft: 0xe3,
	ControlRight: 0xe4,
	ShiftRight: 0xe5,
	AltRight: 0xe6,
	MetaRight: 0xe7,
});

export const modifierBits = { shift: 1, control: 2, alt: 4, meta: 8 };

type Position = { x: number; y: number };
export type InputEvent =
	| ({ type: "move" } & Position)
	| ({ type: "button"; button: number; down: boolean; mods: number } & Position)
	| { type: "key"; hid: number; down: boolean; mods: number }
	| { type: "wheel"; dx: number; dy: number; mods: number };

export function inputFrame(event: InputEvent): Uint8Array<ArrayBuffer> {
	switch (event.type) {
		case "move":
		case "button": {
			const bytes = new Uint8Array(event.type === "move" ? 9 : 12);
			bytes[0] = event.type === "move" ? 1 : 2;
			const data = view(bytes);
			data.setFloat32(1, event.x, true);
			data.setFloat32(5, event.y, true);
			if (event.type === "button")
				bytes.set([event.button, Number(event.down), event.mods], 9);
			return bytes;
		}
		case "key": {
			const bytes = Uint8Array.of(3, 0, 0, Number(event.down), event.mods);
			view(bytes).setUint16(1, event.hid, true);
			return bytes;
		}
		case "wheel": {
			const bytes = Uint8Array.of(4, 0, 0, 0, 0, 0, 0, 0, 0, event.mods);
			const data = view(bytes);
			data.setFloat32(1, event.dx, true);
			data.setFloat32(5, event.dy, true);
			return bytes;
		}
	}
}
