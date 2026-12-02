import { hidForCode, type InputEvent } from "./protocol/input";
import type { Session } from "./protocol/peer";

type Point = { x: number; y: number };
const unit = (value: number) => Math.min(1, Math.max(0, value));
const modifiers = (event: MouseEvent | KeyboardEvent) =>
	Number(event.shiftKey) |
	(Number(event.ctrlKey) << 1) |
	(Number(event.altKey) << 2) |
	(Number(event.metaKey) << 3);
const buttons = [0, 2, 1, 3, 4];
const modifierForHID = (hid: number) => [2, 1, 4, 8][(hid - 224) % 4] ?? 0;

export class Controls {
	enabled = true;
	private direct = false;
	private zoom = 1;
	private origin?: Point;
	private startDistance = 1;
	private startZoom = 1;
	private motion?: "pan" | "pinch";
	private cursor: Point = { x: 0.5, y: 0.5 };
	private heldKeys = new Set<number>();
	private heldButtons = new Set<number>();
	private fingers = new Map<number, Point>();
	private fingerStart = this.cursor;
	private centerStart = this.cursor;
	private largestTouch = 0;
	private touchMoved = false;
	private hold?: number;
	private pendingMove?: Point;
	private moveFrame?: number;

	constructor(
		private readonly session: Session,
		private readonly stage: HTMLElement,
		private readonly video: HTMLVideoElement,
		private readonly indicator: HTMLElement,
		private readonly signal: AbortSignal,
	) {
		const opts = { signal };
		this.video.style.transform = "";
		window.addEventListener(
			"resize",
			() => {
				this.zoom = 1;
				this.origin = undefined;
				this.video.style.transform = "";
			},
			opts,
		);
		stage.addEventListener("pointerdown", this.down, opts);
		stage.addEventListener("pointermove", this.move, opts);
		stage.addEventListener("pointerup", this.up, opts);
		stage.addEventListener("pointercancel", this.release, opts);
		stage.addEventListener(
			"lostpointercapture",
			(event) => {
				if (event.pointerType === "touch" && this.fingers.has(event.pointerId))
					this.release();
			},
			opts,
		);
		stage.addEventListener(
			"wheel",
			(event) => {
				if (!this.enabled) return;
				event.preventDefault();
				this.flushMove();
				const scale =
					event.deltaMode === 1
						? 16
						: event.deltaMode === 2
							? stage.clientHeight
							: 1;
				this.send({
					type: "wheel",
					dx: event.deltaX * scale,
					dy: event.deltaY * scale,
					mods: modifiers(event),
				});
			},
			{ signal, passive: false },
		);
		stage.addEventListener(
			"contextmenu",
			(event) => event.preventDefault(),
			opts,
		);
		stage.addEventListener("keydown", (event) => this.key(event, true), opts);
		stage.addEventListener("keyup", (event) => this.key(event, false), opts);
		stage.addEventListener(
			"paste",
			(event) => {
				if (!this.enabled || !event.clipboardData) return;
				event.preventDefault();
				void this.paste(event.clipboardData.getData("text/plain"));
			},
			opts,
		);
		window.addEventListener("blur", this.release, opts);
		document.addEventListener(
			"visibilitychange",
			() => {
				if (document.hidden) this.release();
			},
			opts,
		);
		stage.addEventListener("blur", this.release, opts);
	}

	private geometry() {
		const bounds = this.stage.getBoundingClientRect();
		const scale = Math.min(
			bounds.width / (this.video.videoWidth || bounds.width || 1),
			bounds.height / (this.video.videoHeight || bounds.height || 1),
		);
		const width = this.video.videoWidth
			? this.video.videoWidth * scale
			: bounds.width;
		const height = this.video.videoHeight
			? this.video.videoHeight * scale
			: bounds.height;
		const origin = this.origin ?? {
			x: (bounds.width - width) / 2,
			y: (bounds.height - height) / 2,
		};
		return {
			left: bounds.left + origin.x,
			top: bounds.top + origin.y,
			width: width * this.zoom,
			height: height * this.zoom,
			bounds,
		};
	}

	private point(point: Point, clamp = false): Point | undefined {
		const box = this.geometry();
		if (!box.width || !box.height) return;
		const x = (point.x - box.left) / box.width;
		const y = (point.y - box.top) / box.height;
		if (clamp || (x >= 0 && x <= 1 && y >= 0 && y <= 1))
			return { x: unit(x), y: unit(y) };
	}

	private send(event: InputEvent) {
		if (this.enabled) this.session.sendInput(event);
	}

	private moveCursor(point: Point, touch: boolean) {
		this.cursor = point;
		this.indicator.hidden = !touch;
		if (touch) {
			const { left, top, width, height, bounds } = this.geometry();
			this.indicator.style.left = `${left - bounds.left + point.x * width}px`;
			this.indicator.style.top = `${top - bounds.top + point.y * height}px`;
		}
		this.send({ type: "move", ...point });
	}

	private cancelMove() {
		if (this.moveFrame !== undefined) cancelAnimationFrame(this.moveFrame);
		this.moveFrame = undefined;
		this.pendingMove = undefined;
	}

	private flushMove = () => {
		const point = this.pendingMove;
		this.cancelMove();
		if (!point || !this.enabled || this.signal.aborted) return;
		const target = this.point(point, this.heldButtons.size > 0);
		if (target) this.moveCursor(target, false);
	};

	private button(button: number, down: boolean, mods = 0) {
		if (down) this.heldButtons.add(button);
		else this.heldButtons.delete(button);
		this.send({ type: "button", ...this.cursor, button, down, mods });
	}

	click(button: number) {
		this.button(button, true);
		this.button(button, false);
	}

	private center() {
		const [a, b] = this.fingers.values();
		return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
	}

	toggleTouchMode() {
		this.release();
		this.direct = !this.direct;
		return this.direct;
	}

	private pairDistance() {
		const [first, second] = this.fingers.values();
		return Math.hypot(second.x - first.x, second.y - first.y);
	}

	private positionAt(x: number, y: number) {
		const { bounds, width, height } = this.geometry();
		const axis = (desired: number, extent: number, viewport: number) =>
			extent <= viewport
				? (viewport - extent) / 2
				: Math.max(viewport - extent, Math.min(0, desired));
		this.origin = {
			x: axis(x, width, bounds.width),
			y: axis(y, height, bounds.height),
		};
		const fittedWidth = width / this.zoom;
		const fittedHeight = height / this.zoom;
		this.video.style.transformOrigin = "0 0";
		this.video.style.transform = `translate(${this.origin.x - ((bounds.width - fittedWidth) * this.zoom) / 2}px, ${this.origin.y - ((bounds.height - fittedHeight) * this.zoom) / 2}px) scale(${this.zoom})`;
	}

	private movePair(previous: Point) {
		const center = this.center();
		if (!this.direct) {
			const origin = this.touchMoved ? previous : this.centerStart;
			const dx = center.x - origin.x;
			const dy = center.y - origin.y;
			if (!this.touchMoved && Math.hypot(dx, dy) <= 7) return;
			this.touchMoved = true;
			this.send({ type: "wheel", dx, dy, mods: 0 });
			return;
		}
		const distance = this.pairDistance();
		if (!this.motion) {
			const travel = Math.hypot(
				center.x - this.centerStart.x,
				center.y - this.centerStart.y,
			);
			const spread = Math.abs(distance - this.startDistance);
			if (spread > 10 && spread > travel * 1.6) this.motion = "pinch";
			else if (travel > 7 && travel * 1.6 >= spread) this.motion = "pan";
			else return;
		}
		this.touchMoved = true;
		const { left, top, bounds } = this.geometry();
		if (this.motion === "pinch") {
			const oldZoom = this.zoom;
			this.zoom = Math.max(
				1,
				Math.min(4, (this.startZoom * distance) / this.startDistance),
			);
			this.positionAt(
				center.x - bounds.left - ((previous.x - left) * this.zoom) / oldZoom,
				center.y - bounds.top - ((previous.y - top) * this.zoom) / oldZoom,
			);
		} else if (this.zoom > 1) {
			this.positionAt(
				left - bounds.left + center.x - previous.x,
				top - bounds.top + center.y - previous.y,
			);
		} else {
			this.send({
				type: "wheel",
				dx: center.x - previous.x,
				dy: center.y - previous.y,
				mods: 0,
			});
		}
	}

	private down = (event: PointerEvent) => {
		if (!this.enabled) return;
		this.cancelMove();
		const point = { x: event.clientX, y: event.clientY };
		this.stage.focus({ preventScroll: true });
		if (event.pointerType === "touch") {
			this.stage.setPointerCapture(event.pointerId);
			this.fingers.set(event.pointerId, point);
			this.largestTouch = Math.max(this.largestTouch, this.fingers.size);
			if (this.fingers.size === 1) {
				this.fingerStart = point;
				this.hold = window.setTimeout(() => {
					if (this.direct) {
						const target = this.point(point);
						if (!target) return;
						this.moveCursor(target, true);
						this.click(1);
					} else this.button(0, true);
					this.touchMoved = true;
				}, 420);
			} else {
				window.clearTimeout(this.hold);
				if (this.heldButtons.has(0)) this.button(0, false);
				if (this.fingers.size === 2) {
					this.centerStart = this.center();
					this.startDistance = Math.max(1, this.pairDistance());
					this.startZoom = this.zoom;
				}
			}
			return;
		}
		const target = this.point(point);
		if (!target || buttons[event.button] === undefined) return;
		this.stage.setPointerCapture(event.pointerId);
		this.moveCursor(target, false);
		this.button(buttons[event.button], true, modifiers(event));
	};

	private move = (event: PointerEvent) => {
		if (!this.enabled) return;
		const point = { x: event.clientX, y: event.clientY };
		if (event.pointerType !== "touch") {
			this.pendingMove = point;
			this.moveFrame ??= requestAnimationFrame(this.flushMove);
			return;
		}
		const previous = this.fingers.get(event.pointerId);
		if (!previous) return;
		const oldCenter = this.fingers.size === 2 ? this.center() : undefined;
		this.fingers.set(event.pointerId, point);
		if (this.largestTouch === 2 && oldCenter) {
			this.movePair(oldCenter);
			return;
		}
		if (this.largestTouch !== 1) return;
		const origin = this.touchMoved ? previous : this.fingerStart;
		const dx = point.x - origin.x;
		const dy = point.y - origin.y;
		if (!this.touchMoved && Math.hypot(dx, dy) <= 7) return;
		this.touchMoved = true;
		window.clearTimeout(this.hold);
		if (this.direct) return;
		const { width, height } = this.geometry();
		if (width && height)
			this.moveCursor(
				{
					x: unit(this.cursor.x + dx / width),
					y: unit(this.cursor.y + dy / height),
				},
				true,
			);
	};

	private up = (event: PointerEvent) => {
		if (event.pointerType !== "touch") {
			this.cancelMove();
			const target = this.point({ x: event.clientX, y: event.clientY }, true);
			if (target) this.moveCursor(target, false);
			if (this.heldButtons.has(buttons[event.button]))
				this.button(buttons[event.button], false, modifiers(event));
			return;
		}
		const point = this.fingers.get(event.pointerId);
		if (!point) return;
		this.fingers.delete(event.pointerId);
		window.clearTimeout(this.hold);
		if (this.fingers.size) return;
		if (!this.touchMoved && this.largestTouch <= (this.direct ? 1 : 2)) {
			const target = this.direct ? this.point(point) : this.cursor;
			if (target) {
				this.moveCursor(target, true);
				this.click(this.largestTouch === 2 ? 1 : 0);
			}
		}
		this.release();
	};

	private key(event: KeyboardEvent, down: boolean) {
		if (!this.enabled || event.isComposing) return;
		const hid = hidForCode[event.code];
		if (!hid) return;
		if (event.code === "KeyV" && (event.ctrlKey || event.metaKey)) return;
		event.preventDefault();
		if (down) this.heldKeys.add(hid);
		else this.heldKeys.delete(hid);
		this.send({ type: "key", hid, down, mods: modifiers(event) });
	}

	shortcut(...codes: string[]) {
		if (!this.enabled) return;
		this.release();
		const keys = codes.map((code) => hidForCode[code]).filter(Boolean);
		let mods = 0;
		for (const hid of keys) {
			mods |= modifierForHID(hid);
			this.send({ type: "key", hid, down: true, mods });
		}
		for (const hid of keys.reverse()) {
			mods &= ~modifierForHID(hid);
			this.send({ type: "key", hid, down: false, mods });
		}
	}

	async paste(text: string) {
		if (!this.enabled) return false;
		try {
			await this.session.clipboard(text);
			if (this.signal.aborted) return false;
			this.shortcut(
				this.session.hostOS === "darwin" ? "MetaLeft" : "ControlLeft",
				"KeyV",
			);
			return true;
		} catch (error) {
			this.stage.dispatchEvent(
				new CustomEvent("controlerror", { detail: error }),
			);
			return false;
		}
	}

	text(value: string) {
		for (const character of value) {
			const letter = /^[a-z]$/i.test(character)
				? `Key${character.toUpperCase()}`
				: undefined;
			const code =
				letter ??
				(/^\d$/.test(character)
					? `Digit${character}`
					: character === " "
						? "Space"
						: undefined);
			if (!code) {
				void this.paste(value);
				return;
			}
		}
		for (const character of value) {
			const code =
				character === " "
					? "Space"
					: /^\d$/.test(character)
						? `Digit${character}`
						: `Key${character.toUpperCase()}`;
			this.shortcut(
				...(/^[A-Z]$/.test(character) ? ["ShiftLeft", code] : [code]),
			);
		}
	}

	release = () => {
		this.cancelMove();
		window.clearTimeout(this.hold);
		for (const hid of this.heldKeys)
			this.send({ type: "key", hid, down: false, mods: 0 });
		for (const button of this.heldButtons) this.button(button, false);
		this.heldKeys.clear();
		this.fingers.clear();
		this.largestTouch = 0;
		this.touchMoved = false;
		this.motion = undefined;
	};
}
