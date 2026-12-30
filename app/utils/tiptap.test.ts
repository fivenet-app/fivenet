import type { Extensions } from '@tiptap/core';
import { Blockquote } from '@tiptap/extension-blockquote';
import Document from '@tiptap/extension-document';
import { Heading } from '@tiptap/extension-heading';
import { Paragraph } from '@tiptap/extension-paragraph';
import Text from '@tiptap/extension-text';
import UniqueID from '@tiptap/extension-unique-id';
import { renderToString } from '@vue/server-renderer';
import { describe, expect, it } from 'vitest';
import { createSSRApp, h } from 'vue';
import { Struct } from '~~/gen/ts/google/protobuf/struct';
import { NodeType, type RichTextHtmlNode } from '~~/gen/ts/resources/common/content/content';
import { isEmptyDoc, isEmptyRichContentDoc, isSameDoc, renderToVueVNode, tiptapTextPreview } from './tiptap';

describe('renderToVueVNode', () => {
    it('renders stored heading IDs as both HTML and Tiptap anchors', async () => {
        const vnode = renderToVueVNode({
            extensions: [Document, Text, Heading, UniqueID.configure({ types: ['heading'] })],
            content: {
                type: 'doc',
                content: [
                    { type: 'heading', attrs: { level: 2, id: 'heading-123' }, content: [{ type: 'text', text: 'Title' }] },
                ],
            },
        });
        const html = await renderToString(createSSRApp({ render: () => h('div', null, [vnode]) }));
        expect(html).toContain('data-id="heading-123"');
        expect(html).toMatch(/\sid="heading-123"/);
        expect(html).toContain('<h2');
    });
});

describe('isSameDoc', () => {
    it('should return true for identical documents', () => {
        const extensions: Extensions = [Document, Text, Blockquote, Paragraph];
        const docA = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello' }] }] };
        const docB = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello' }] }] };

        expect(isSameDoc(docA, docB, extensions)).toBe(true);
    });

    it('should return false for different documents', () => {
        const extensions: Extensions = [Document, Text, Blockquote, Paragraph];
        const docA = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello' }] }] };
        const docB = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'World' }] }] };

        expect(isSameDoc(docA, docB, extensions)).toBe(false);
    });
});

describe('tiptapTextPreview', () => {
    it('should generate a text preview from a document', () => {
        const doc = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello World' }] }] };
        const preview = tiptapTextPreview(doc, 7);

        expect(preview).toBe('Hello…');
    });

    it('should generate a text preview from a document without ellipsis', () => {
        const doc = {
            type: 'doc',
            content: [
                {
                    type: 'paragraph',
                    content: [
                        { type: 'text', text: 'Hello ' },
                        { type: 'text', text: 'World' },
                    ],
                },
            ],
        };
        const preview = tiptapTextPreview(doc, 11);

        expect(preview).toBe('Hello World');
    });

    it('should handle empty documents', () => {
        const doc = { type: 'doc', content: [] };
        const preview = tiptapTextPreview(doc, 5);

        expect(preview).toBe('');
    });

    it('should not become empty when the document starts with hard breaks', () => {
        const doc = {
            type: 'doc',
            content: [
                {
                    type: 'paragraph',
                    content: [
                        { type: 'hardBreak' },
                        {
                            type: 'image',
                            attrs: {
                                src: 'IMAGE_URL',
                                alt: null,
                            },
                        },
                    ],
                },
                {
                    type: 'paragraph',
                    content: [
                        {
                            type: 'text',
                            text: 'Die Immobilienagentur Dynasty 8 verkauft im Namen ihres Kunden die Immobilie.',
                        },
                    ],
                },
            ],
        };

        expect(tiptapTextPreview(doc, 1)).toBe('…');
        expect(tiptapTextPreview(doc, 40)).toContain('[Image]');
    });

    it('should include map blocks in previews', () => {
        const doc = {
            type: 'doc',
            content: [
                {
                    type: 'mapBlock',
                    attrs: {
                        x: 12.34,
                        y: 56.78,
                        zoom: 3,
                        postal: '12345',
                    },
                },
            ],
        };

        expect(tiptapTextPreview(doc, 120)).toContain('[Map: 12345');
    });

    it('should include penalty calculators in previews', () => {
        const doc = {
            type: 'doc',
            content: [
                {
                    type: 'penaltyCalculator',
                },
            ],
        };

        expect(tiptapTextPreview(doc, 120)).toContain('[Penalty Calculator]');
    });
});

describe('isEmptyDoc', () => {
    it('should handle legacy HTML strings', () => {
        expect(isEmptyDoc('<p>Zahlung von $1.394.550,00 für 3 Monate FiveNet.</p>')).toBe(false);
        expect(isEmptyDoc('<p></p>')).toBe(true);
    });

    it('should treat malformed HTML as non-empty', () => {
        expect(isEmptyDoc('<script')).toBe(false);
    });

    it('should return true for empty documents', () => {
        const doc = { type: 'doc', content: [] };

        expect(isEmptyDoc(doc)).toBe(true);
    });

    it('should return false for non-empty documents', () => {
        const doc = { type: 'doc', content: [{ type: 'paragraph', content: [{ type: 'text', text: 'Hello' }] }] };

        expect(isEmptyDoc(doc)).toBe(false);
    });

    it('should handle Struct input', () => {
        const struct = Struct.fromJson({ fields: { content: { listValue: { values: [] } } } });

        expect(isEmptyDoc(struct)).toBe(true);
    });

    it('should return false for docs that begin with hardBreak but have later content', () => {
        const doc = {
            type: 'doc',
            content: [
                {
                    type: 'paragraph',
                    content: [{ type: 'hardBreak' }],
                },
                {
                    type: 'paragraph',
                    content: [{ type: 'text', text: 'Kaufinformationen :' }],
                },
            ],
        };

        expect(isEmptyDoc(doc)).toBe(false);
    });

    it('should return false for docs that only contain penalty calculators', () => {
        const doc = {
            type: 'doc',
            content: [
                {
                    type: 'penaltyCalculator',
                },
            ],
        };

        expect(isEmptyDoc(doc)).toBe(false);
    });
});

describe('isEmptyRichContentDoc', () => {
    it('should return true for empty rich content documents', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [{ type: NodeType.ELEMENT, tag: 'p', content: [], attrs: {} }],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(true);
    });

    it('should return false for non-empty rich content documents', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                {
                    type: NodeType.ELEMENT,
                    tag: 'p',
                    content: [
                        {
                            type: NodeType.ELEMENT,
                            tag: 'p',
                            content: [{ type: NodeType.TEXT, tag: 'text', text: 'Hello', content: [], attrs: {} }],
                            attrs: {},
                        },
                    ],
                    attrs: {},
                },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(false);
    });

    it('should return false for non-paragraph nodes', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                {
                    type: NodeType.ELEMENT,
                    tag: 'div',
                    content: [
                        {
                            type: NodeType.ELEMENT,
                            tag: 'div',
                            content: [{ type: NodeType.TEXT, tag: 'text', text: 'Hello', content: [], attrs: {} }],
                            attrs: {},
                        },
                    ],
                    attrs: {},
                },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(false);
    });

    it('should return false for nested heading text content', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                { type: NodeType.ELEMENT, tag: 'p', content: [], attrs: {} },
                {
                    type: NodeType.ELEMENT,
                    tag: 'h3',
                    content: [
                        {
                            type: NodeType.ELEMENT,
                            tag: 'span',
                            content: [
                                {
                                    type: NodeType.TEXT,
                                    tag: 'strong',
                                    content: [
                                        {
                                            type: NodeType.TEXT,
                                            tag: 'text',
                                            text: 'Test Dokument',
                                            content: [],
                                            attrs: {},
                                        },
                                    ],
                                    attrs: {},
                                },
                            ],
                            attrs: {},
                        },
                    ],
                    attrs: {},
                },
                { type: NodeType.ELEMENT, tag: 'hr', content: [], attrs: {} },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(false);
    });

    it('should return false for map embeds', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                {
                    type: NodeType.ELEMENT,
                    tag: 'span',
                    content: [],
                    attrs: {
                        'data-embed': 'map',
                        'data-map-x': '12.34',
                        'data-map-y': '56.78',
                        'data-map-zoom': '3',
                    },
                },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(false);
    });

    it('should return false for div map fallback embeds', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                {
                    type: NodeType.ELEMENT,
                    tag: 'div',
                    content: [],
                    attrs: {
                        'data-embed': 'map',
                        'data-map-x': '12.34',
                        'data-map-y': '56.78',
                        'data-map-zoom': '3',
                    },
                },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(false);
    });

    it('should return false for penalty calculator embeds', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                {
                    type: NodeType.ELEMENT,
                    tag: 'div',
                    content: [],
                    attrs: {
                        'data-embed': 'penalty-calculator',
                        'data-type': 'penalty-calculator',
                    },
                },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(false);
    });

    it('should ignore non-div penalty calculator embeds', () => {
        const doc: RichTextHtmlNode = {
            type: NodeType.DOC,
            tag: 'body',
            content: [
                {
                    type: NodeType.ELEMENT,
                    tag: 'span',
                    content: [],
                    attrs: {
                        'data-embed': 'penalty-calculator',
                        'data-type': 'penalty-calculator',
                    },
                },
            ],
            attrs: {},
        };

        expect(isEmptyRichContentDoc(doc)).toBe(true);
    });
});
