/* eslint-disable @typescript-eslint/no-explicit-any */
// Based on the TaskItem extension from tiptap editor
//
// https://github.com/ueberdosis/tiptap/blob/main/packages/extension-task-item/src/task-item.ts

import { mergeAttributes, Node } from '@tiptap/core';
import type { Node as ProseMirrorNode } from '@tiptap/pm/model';
import { TextSelection } from '@tiptap/pm/state';
import { VueNodeViewRenderer } from '@tiptap/vue-3';
import CheckboxStandaloneNodeView from '~/components/partials/editor/CheckboxStandaloneNodeView.vue';

export interface CheckboxStandaloneOptions {
    /**
     * A callback function that is called when the checkbox is clicked while the editor is in readonly mode.
     * @param node The prosemirror node of the task item
     * @param checked The new checked state
     * @returns boolean
     */
    onReadOnlyChecked?: (node: ProseMirrorNode, checked: boolean) => boolean;

    /**
     * HTML attributes to add to the task item element.
     * @default {}
     * @example { class: 'foo' }
     */
    HTMLAttributes: Record<string, any>;
}

declare module '@tiptap/core' {
    interface Commands<ReturnType> {
        checkboxStandalone: {
            /**
             * Toggle a checkbox standalone
             * @example editor.commands.addCheckboxStandalone()
             */
            addCheckboxStandalone: () => ReturnType;
        };
    }
}

/**
 * This extension allows you to create task items.
 * @see https://www.tiptap.dev/api/nodes/task-item
 */
export const CheckboxStandalone = Node.create<CheckboxStandaloneOptions>({
    name: 'checkboxStandalone',

    atom: true,
    inline: true,
    group: 'inline',
    selectable: false,

    addOptions() {
        return {
            HTMLAttributes: {},
        };
    },

    addAttributes() {
        return {
            checked: {
                default: false,
                keepOnSplit: false,
                parseHTML: (element) => {
                    const dataChecked = element.getAttribute('data-checked');

                    return dataChecked === '' || dataChecked === 'true';
                },
                renderHTML: (attributes) => ({
                    'data-checked': attributes.checked,
                }),
            },
        };
    },

    parseHTML() {
        return [
            {
                tag: `span[data-type="${this.name}"]`,
                priority: 51,
            },
        ];
    },

    renderHTML({ node, HTMLAttributes }) {
        return [
            'span',
            mergeAttributes(this.options.HTMLAttributes, HTMLAttributes, {
                'data-type': this.name,
            }),
            [
                'label',
                [
                    'input',
                    {
                        type: 'checkbox',
                        checked: node.attrs.checked ? 'checked' : null,
                        disabled: 'disabled',
                    },
                ],
                ' ',
            ],
        ];
    },

    addNodeView() {
        return VueNodeViewRenderer(CheckboxStandaloneNodeView);
    },

    addCommands() {
        return {
            addCheckboxStandalone:
                () =>
                ({ tr, dispatch }) => {
                    const { from, to } = tr.selection;
                    const checkbox = this.type.create();

                    tr.replaceWith(from, to, checkbox);
                    tr.setSelection(TextSelection.near(tr.doc.resolve(from + checkbox.nodeSize), 1));

                    if (dispatch) dispatch(tr);

                    return true;
                },
        };
    },
});
