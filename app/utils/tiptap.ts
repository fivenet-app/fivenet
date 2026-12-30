import { getSchema, type Extensions, type JSONContent } from '@tiptap/core';
import type { DOMOutputSpec, Mark as PMMark, Node as PMNode } from 'prosemirror-model';
import { Fragment, h, type VNodeChild } from 'vue';
import { Struct } from '~~/gen/ts/google/protobuf/struct';
import { NodeType, type RichTextHtmlNode } from '~~/gen/ts/resources/common/content/content';
import { textEllipsisChar } from './strings';

export const emptyDoc = { type: 'doc', content: [] } as const;

/* eslint-disable @typescript-eslint/no-explicit-any */
export function isSameDoc(a: JSONContent, b: JSONContent, extensions: Extensions) {
    const schema = getSchema(extensions);

    const nodeA = schema.nodeFromJSON(a);
    const nodeB = schema.nodeFromJSON(b);

    return nodeA.eq(nodeB);
}

export type VueStaticRendererOptions = {
    /**
     * Optional overrides (like nodeMapping/markMapping in static-renderer).
     * If provided for a name, it wins over schema.toDOM.
     */
    nodeMapping?: Record<string, (ctx: { node: PMNode; children: VNodeChild[] }) => VNodeChild>;
    markMapping?: Record<string, (ctx: { mark: PMMark; children: VNodeChild }) => VNodeChild>;

    /**
     * Fallbacks if schema has no toDOM.
     */
    unhandledNode?: (ctx: { name: string; node: PMNode; children: VNodeChild[] }) => VNodeChild;
    unhandledMark?: (ctx: { name: string; mark: PMMark; children: VNodeChild }) => VNodeChild;
};

export function renderToVueVNode(args: {
    extensions: Extensions;
    content: JSONContent | PMNode;
    options?: VueStaticRendererOptions;
}): VNodeChild {
    const { extensions, content, options } = args;
    const schema = getSchema(extensions);

    const doc: PMNode =
        typeof (content as any)?.type?.name === 'string' ? (content as PMNode) : schema.nodeFromJSON(content as JSONContent);

    const nodeMapping = options?.nodeMapping ?? {};
    const markMapping = options?.markMapping ?? {};

    const renderNode = (node: PMNode): VNodeChild => {
        // Text nodes: render text and wrap with marks using mark.toDOM
        if (node.isText) {
            let out: VNodeChild = node.text ?? '';

            for (const mark of node.marks) {
                const name = mark.type.name;

                const mapped = markMapping[name];
                if (mapped) {
                    out = mapped({ mark, children: out });
                    continue;
                }

                const toDOM = mark.type.spec.toDOM;
                if (toDOM) {
                    const spec = toDOM(mark, true);
                    out = domSpecToVNode(spec, out);
                    continue;
                }

                out = options?.unhandledMark ? options.unhandledMark({ name, mark, children: out }) : out;
            }

            return out;
        }

        // Non-text: render children, then build element from node.toDOM
        const children: VNodeChild[] = [];
        node.forEach((child) => children.push(renderNode(child)));

        const name = node.type.name;

        const mapped = nodeMapping[name];
        if (mapped) return mapped({ node, children });

        const toDOM = node.type.spec.toDOM;
        if (toDOM) {
            const spec = toDOM(node) as DOMOutputSpec;
            return domSpecToVNode(spec, children);
        }

        return options?.unhandledNode ? options.unhandledNode({ name, node, children }) : h(Fragment, null, children);
    };

    return renderNode(doc);
}

/**
 * Convert ProseMirror DOMOutputSpec into Vue VNodes.
 * Handles:
 *  - ["tag", {attrs?}, ...children]
 *  - 0 placeholder = insert provided children
 *  - nested specs
 *  - string children
 */
function domSpecToVNode(spec: DOMOutputSpec, children: VNodeChild | VNodeChild[]): VNodeChild {
    // If spec is a string, it’s a tag name with no attrs/children.
    if (typeof spec === 'string') {
        return h(spec, null, Array.isArray(children) ? children : [children]);
    }

    // ProseMirror also allows actual DOM Nodes in DOMOutputSpec,
    // but on the server we can’t create them. Treat as empty.
    if (!Array.isArray(spec)) {
        return Array.isArray(children) ? h(Fragment, null, children) : children;
    }

    const [tag, maybeAttrs, ...rest] = spec;

    const hasAttrs =
        maybeAttrs && typeof maybeAttrs === 'object' && !Array.isArray(maybeAttrs) && !(maybeAttrs as any).nodeType;

    const specAttrs = (hasAttrs ? maybeAttrs : null) as Record<string, any> | null;
    const attrs =
        typeof tag === 'string' && /^h[1-6]$/.test(tag) && specAttrs?.['data-id']
            ? { ...specAttrs, id: specAttrs['data-id'] }
            : specAttrs;
    const content = (hasAttrs ? rest : [maybeAttrs, ...rest]) as any[];

    const renderedChildren: VNodeChild[] = [];

    for (const part of content) {
        if (part === 0) {
            if (Array.isArray(children)) renderedChildren.push(...children);
            else renderedChildren.push(children);
            continue;
        }

        if (part == null) continue;

        if (typeof part === 'string') {
            renderedChildren.push(part);
            continue;
        }

        // nested DOMOutputSpec
        renderedChildren.push(domSpecToVNode(part as DOMOutputSpec, children));
    }

    return h(tag as any, attrs, renderedChildren);
}

type ExtractTextOptions = {
    /**
     * When true, inserts newlines between block-ish nodes.
     * Good for previews and diffs.
     */
    blockSeparators?: boolean;

    /**
     * Replace repeated whitespace/newlines with single spaces in the final output.
     */
    collapseWhitespace?: boolean;

    /**
     * Suffix appended when output is truncated.
     */
    ellipsis?: string;

    /**
     * Limit elements processed.
     */
    limit?: number;
};

const ExtractTextOptionsDEFAULTS: Required<ExtractTextOptions> = {
    blockSeparators: true,
    collapseWhitespace: true,
    ellipsis: textEllipsisChar,
    limit: 150,
};

export function tiptapTextPreview(
    doc: JSONContent | null | undefined,
    maxChars: number,
    options: ExtractTextOptions = {},
): string {
    const opt = { ...ExtractTextOptionsDEFAULTS, ...options };
    if (!doc || maxChars <= 0) return '';

    let out = '';
    let remaining = maxChars;
    let truncated = false;

    const push = (s: string, { softSeparator = false }: { softSeparator?: boolean } = {}) => {
        if (!s || remaining <= 0) return;
        if (softSeparator && !/\S/.test(out)) return;

        // Avoid expensive rune splitting. JS strings are UTF-16, so "chars" here are code units.
        // For UI previews this is usually fine.
        if (s.length <= remaining) {
            out += s;
            remaining -= s.length;
        } else {
            out += s.slice(0, remaining);
            remaining = 0;
            truncated = true;
        }
    };

    const blockBefore = (type?: string) => {
        if (!opt.blockSeparators) return;
        if (!type) return;

        // Separate blocks so words don't fuse
        switch (type) {
            case 'paragraph':
            case 'heading':
            case 'image':
            case 'blockquote':
            case 'codeBlock':
            case 'bulletList':
            case 'orderedList':
            case 'listItem':
            case 'taskList':
            case 'taskItem':
            case 'table':
            case 'tableRow':
                // If there's already content and we don't end with whitespace, add a newline
                if (out && !/\s$/.test(out)) push('\n', { softSeparator: true });
                return;
        }
    };

    const blockAfter = (type?: string) => {
        if (!opt.blockSeparators) return;
        if (!type) return;

        switch (type) {
            case 'paragraph':
            case 'heading':
            case 'image':
            case 'blockquote':
            case 'codeBlock':
            case 'listItem':
            case 'taskItem':
            case 'tableRow':
                if (out && !/\s$/.test(out)) push('\n', { softSeparator: true });
                return;
        }
    };

    const walk = (node: any) => {
        if (!node || remaining <= 0 || --opt.limit < 1) return;

        if (Array.isArray(node)) {
            for (const n of node) {
                if (remaining <= 0) break;
                walk(n);
            }
            return;
        }

        if (typeof node !== 'object') return;

        const type: string | undefined = node.type;

        // Ignore tables for text preview
        if (type === 'table' || type === 'tableRow' || type === 'tableCell' || type === 'tableHeader') {
            return;
        }

        // Text
        if (type === 'text') {
            push(String(node.text ?? ''));
            return;
        }

        if (type === 'hardBreak') {
            push(opt.blockSeparators ? '\n' : ' ', { softSeparator: true });
            return;
        }

        if (type === 'mention') {
            const label = node.attrs?.label ?? node.attrs?.name ?? node.attrs?.id;
            push(label ? String(label) : '@mention');
            return;
        }

        if (type === 'image') {
            const alt = node.attrs?.alt;
            push(alt ? `[Image: ${String(alt)}]` : '[Image]');
            return;
        }

        if (type === 'mapBlock') {
            const postal = node.attrs?.postal;
            const coords = `${Number(node.attrs?.x ?? 0).toFixed(2)}, ${Number(node.attrs?.y ?? 0).toFixed(2)}`;
            push(postal ? `[Map: ${String(postal)} ${coords}]` : `[Map: ${coords}]`);
            return;
        }

        if (type === 'penaltyCalculator') {
            push('[Penalty Calculator]');
            return;
        }

        if (type === 'taskItem') {
            const checked = !!node.attrs?.checked;
            push(checked ? '[x] ' : '[ ] ');
        }

        blockBefore(type);

        if (node.content) {
            walk(node.content);
        }

        blockAfter(type);
    };

    walk(doc);

    let result = out;

    if (opt.collapseWhitespace) {
        // collapse internal whitespace but keep it readable
        result = result.replace(/\s+/g, ' ').trim();
    } else {
        result = result.trimEnd();
    }

    if (truncated && opt.ellipsis) {
        // Ensure we don't exceed maxChars by much (ellipsis might add 1 char)
        if (result.length >= maxChars) {
            result = result.slice(0, Math.max(0, maxChars - opt.ellipsis.length)).trimEnd();
        }
        result += opt.ellipsis;
    }

    return result;
}

export function isEmptyDoc(content: Struct | JSONContent | string | null | undefined): boolean {
    if (!content) return true;

    // Legacy content can still be returned as raw HTML while old comments are
    // being migrated. It is not a Tiptap document and must not be passed to
    // the `in` operator below.
    if (typeof content === 'string') {
        // Scan tags conservatively for the emptiness check and retain any
        // unterminated tag as content rather than accidentally dropping it.
        for (let i = 0; i < content.length; i++) {
            if (content[i] !== '<') {
                if (!/\s/.test(content[i]!)) return false;
                continue;
            }

            const tagEnd = content.indexOf('>', i + 1);
            if (tagEnd === -1) return false;

            i = tagEnd;
        }

        return true;
    }

    let c: JSONContent;
    if ('fields' in content) {
        c = Struct.toJson(content as Struct) as JSONContent;
    } else {
        c = content as JSONContent;
    }

    return !c.content || c.content.length === 0 || tiptapTextPreview(c, 1, { limit: 25 }).length === 0;
}

export function isEmptyRichContentDoc(content: RichTextHtmlNode | null | undefined): boolean {
    if (!content) return true;

    const contentfulVoidTags = ['img', 'hr'];
    const maxNodeVisits = 15;
    let nodeVisits = 0;

    const hasVisibleContent = (node: RichTextHtmlNode | null | undefined): boolean => {
        if (!node) return false;
        if (nodeVisits++ >= maxNodeVisits) {
            // Max node visits reached; treat as non-empty to avoid false-empty results.
            return true;
        }

        if ((node.text ?? '').trim().length > 0) return true;

        if (
            (node.tag.toLowerCase() === 'span' || node.tag.toLowerCase() === 'div') &&
            (node.attrs?.['data-embed'] === 'map' || node.attrs?.['data-type'] === 'map')
        ) {
            return true;
        }

        if (node.type === NodeType.ELEMENT && contentfulVoidTags.includes(node.tag.toLowerCase())) return true;

        if (
            node.tag.toLowerCase() === 'div' &&
            (node.attrs?.['data-embed'] === 'penalty-calculator' ||
                node.attrs?.['data-type'] === 'penalty-calculator' ||
                node.attrs?.['data-type'] === 'penaltyCalculator')
        ) {
            return true;
        }

        if (!node.content || node.content.length === 0) return false;

        for (const child of node.content) {
            if (hasVisibleContent(child)) return true;
        }

        return false;
    };

    return !hasVisibleContent(content);
}
