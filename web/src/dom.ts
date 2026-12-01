export function element<T extends HTMLElement = HTMLElement>(
	selector: string,
): T {
	const node = document.querySelector<T>(selector);
	if (!node) throw new Error(`缺少页面元素 ${selector}`);
	return node;
}
