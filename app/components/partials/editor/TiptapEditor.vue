<script lang="ts" setup>
import type { HTMLAttributes } from 'vue';
import type { EditorContentType, EditorEmojiMenuItem, EditorSuggestionMenuItem, FormError } from '@nuxt/ui';
import { formErrorsInjectionKey } from '@nuxt/ui/runtime/composables/useFormField.js';
import type { ClientStreamingCall, RpcOptions } from '@protobuf-ts/runtime-rpc';
import { getSchema, type Editor, type Extensions, type JSONContent } from '@tiptap/core';
import Collaboration from '@tiptap/extension-collaboration';
import CollaborationCaret from '@tiptap/extension-collaboration-caret';
import { gitHubEmojis } from '@tiptap/extension-emoji';
import { UndoRedo } from '@tiptap/extensions';
import { generateJSON } from '@tiptap/html';
import type { Schema } from '@tiptap/pm/model';
import { initProseMirrorDoc, prosemirrorJSONToYDoc, type ProsemirrorMapping } from '@tiptap/y-tiptap';
import * as Y from 'yjs';
import { toPenaltyCalculatorData, type SelectedPenalty } from '~/components/quickbuttons/penaltycalculator/helpers';
import { DeleteImageTracker } from '~/composables/tiptap/extensions/DeleteImageTracker';
import { EmbeddedImageGuard } from '~/composables/tiptap/extensions/EmbeddedImageGuard';
import AutoLinkIds from '~/composables/tiptap/extensions/AutoLinkIds';
import { imageUploadPlugin } from '~/composables/tiptap/extensions/ImageUploadPlugin';
import type { UploadNamespaces } from '~/composables/useFileUploader';
import type GrpcProvider from '~/composables/yjs/yjs';
import { PenaltyCalculatorData, type DocumentData } from '~~/gen/ts/resources/documents/data/data';
import type { File as FileGrpc } from '~~/gen/ts/resources/file/file';
import type { UploadFileRequest, UploadFileResponse } from '~~/gen/ts/resources/file/filestore';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import TiptapToolbar from './TiptapToolbar.vue';
import YJSUserPopover from './YJSUserPopover.vue';

const props = withDefaults(
    defineProps<{
        contentType?: EditorContentType;
        name?: string;
        wrapperClass?: HTMLAttributes['class'];
        limit?: number;
        fileLimit?: number;
        disabled?: boolean;
        placeholder?: string;
        hideToolbar?: boolean;
        disableImages?: boolean;
        enableImagesJobAssets?: boolean;
        showPenaltyCalculatorButton?: boolean;
        disablePenaltyCalculatorBlockEditing?: boolean;
        enablePenaltyCalculatorBlockRemoval?: boolean;
        historyType?: string;
        enableCollab?: boolean;
        disableAutoLinkIds?: boolean;
        embeddedImageBlockedContext?: 'document' | 'template' | 'generic';

        extensions?: Extensions;

        saving?: boolean;

        targetId?: number;
        filestoreNamespace?: UploadNamespaces;
        filestoreService?: (options?: RpcOptions) => ClientStreamingCall<UploadFileRequest, UploadFileResponse>;
    }>(),
    {
        contentType: 'json',
        name: undefined,
        wrapperClass: '',
        limit: 0,
        fileLimit: 5,
        disabled: false,
        placeholder: '',
        hideToolbar: false,
        disableImages: false,
        enableImagesJobAssets: false,
        showPenaltyCalculatorButton: false,
        disablePenaltyCalculatorBlockEditing: false,
        enablePenaltyCalculatorBlockRemoval: false,
        historyType: undefined,
        enableCollab: false,
        disableAutoLinkIds: false,
        embeddedImageBlockedContext: 'generic',

        extensions: () => [],

        saving: false,

        targetId: undefined,
        filestoreNamespace: undefined,
        filestoreService: undefined,
    },
);

const emits = defineEmits<{
    (e: 'file-uploaded', file: FileGrpc): void;
}>();

defineOptions({
    inheritAttrs: false,
});

const modelValue = defineModel<JSONContent | string | undefined>({ required: true });
const files = defineModel<FileGrpc[]>('files', {
    default: () => [],
});

provide('tiptap:disablePenaltyCalculatorBlockEditing', toRef(props, 'disablePenaltyCalculatorBlockEditing'));
provide('tiptap:enablePenaltyCalculatorBlockRemoval', toRef(props, 'enablePenaltyCalculatorBlockRemoval'));

const selectedPenalties = useState<SelectedPenalty[]>('quickButton:penaltyCalculator:selected', () => [] as SelectedPenalty[]);
const reduction = useState<number>('quickButton:penaltyCalculator:reduction', () => 0);
const localDocumentData = ref<DocumentData | undefined>();
const documentData = inject<Ref<DocumentData | undefined>>('documents:editor:data', localDocumentData);

const logger = useLogger('📄 Editor' + (props.name ? ` ${props.name}` : ''));

const { activeChar } = useAuth();

const { t } = useI18n();

const notifications = useNotificationsStore();

const settingsStore = useSettingsStore();
const { editor: editorSettings } = storeToRefs(settingsStore);

const { uploadImages } = useImageUpload();

const extensions = useTiptapEditor(toRef(props, 'limit'), toRef(props, 'placeholder'));

extensions.push(
    EmbeddedImageGuard.configure({
        onBlocked: () => {
            notifications.add({
                title: { key: 'components.partials.tiptap_editor.notifications.embedded_image_blocked.title', parameters: {} },
                description: {
                    key: `components.partials.tiptap_editor.notifications.embedded_image_blocked.${props.embeddedImageBlockedContext}`,
                    parameters: {},
                },
                type: NotificationType.ERROR,
            });
        },
    }),
);

if (!props.disableAutoLinkIds) {
    extensions.push(AutoLinkIds);
}

if (!props.disableImages) {
    extensions.push(
        DeleteImageTracker.configure({
            onRemoved: (ids) => {
                if (!files.value) return;

                ids.forEach((id) => {
                    if (!files.value) return;

                    if (hasFileById(files.value, id)) {
                        const idx = files.value.findIndex((f) => f.id === id);
                        if (idx > -1) files.value.splice(idx, 1);
                    }
                    logger.info('Removed file:', id);
                });
            },
        }),
    );
}

const ydoc = inject<Y.Doc | undefined>('yjsDoc', undefined);
const yjsProvider = inject<GrpcProvider | undefined>('yjsProvider', undefined);

// This component can remount while its parent keeps the provider alive (for
// example, when document data is refreshed). Do not wait for another sync
// event when that provider has already completed its handshake.
const loading = ref(props.enableCollab && ydoc !== undefined && yjsProvider !== undefined && !yjsProvider.isSynced);

function seedDocument(schema: Schema, value: JSONContent | string): void {
    let seedDoc: Y.Doc;
    if (typeof value === 'string') {
        if (value === '') return;

        // HTML -> ProseMirror JSON
        const json = generateJSON(value, [...extensions, ...markRaw(props.extensions)], { preserveWhitespace: 'full' });
        // ProseMirror JSON -> Yjs update in-place
        seedDoc = prosemirrorJSONToYDoc(schema, json, 'content');
    } else {
        if (!value.content || value.content.length === 0) return;

        logger.info('Seeding document content into Yjs document');

        // ProseMirror JSON -> Yjs update in-place
        seedDoc = prosemirrorJSONToYDoc(schema, value, 'content');
    }

    // Merge that doc's state into the live document
    Y.applyUpdate(ydoc!, Y.encodeStateAsUpdate(seedDoc));

    syncPenaltyCalculatorData(unref(editor)!);
}

let yjsSchema: Schema | undefined = undefined;

if (props.enableCollab && ydoc && yjsProvider) {
    const ourName = `${activeChar.value?.firstname} ${activeChar.value?.lastname}`;
    const user = {
        id: activeChar.value!.userId,
        name: ourName,
        color: stringToColor(ourName),
    };

    yjsSchema = getSchema([...extensions, ...markRaw(props.extensions)]);

    const yXml = ydoc.getXmlFragment('content');
    // An empty Yjs fragment is valid before the provider has synced, but it
    // cannot be converted to a ProseMirror document because `doc` requires a
    // block child. The editor starts with an empty paragraph and the Yjs
    // binding will populate it once the fragment is seeded or synced.
    const mapping: ProsemirrorMapping = yXml.length === 0 ? new Map() : initProseMirrorDoc(yXml, yjsSchema).mapping;

    extensions.push(
        Collaboration.configure({
            document: ydoc,
            field: 'content',
            ySyncOptions: { mapping: mapping },
        }),
        CollaborationCaret.configure({
            provider: yjsProvider,
            user: user,
            // Skip rendering if it's your own cursor
            render: (user): HTMLElement => {
                if (user.id === yjsProvider.ydoc.clientID) {
                    // returns nothing -> no widget for your own cursor
                    return new HTMLElement();
                }
                // Otherwise build the "remote" cursor as normal:
                const cursor = document.createElement('span');
                cursor.classList.add('collaboration-cursor__caret');
                cursor.setAttribute('style', `border-color: ${user.color}`);

                const label = document.createElement('div');
                label.classList.add('collaboration-cursor__label');
                label.setAttribute('style', `background-color: ${user.color}`);
                label.insertBefore(document.createTextNode(user.name), null);

                cursor.insertBefore(label, null);
                return cursor;
            },
            // Same for text selections
            selectionRender: (user) => {
                if (user.id === yjsProvider.ydoc.clientID) {
                    return {};
                }
                return {
                    nodeName: 'span',
                    class: 'collaboration-cursor__selection',
                    style: `background-color: ${user.color}`,
                    'data-user': user.name,
                };
            },
        }),
    );

    const onSync = (synced: boolean) => {
        logger.info('Yjs sync event:', synced);
        if (!synced) {
            loading.value = true;
            return;
        }

        // Seed only a new room. A synced provider can emit again after a reconnect;
        // applying the persisted model to an existing Yjs fragment would append the
        // initial document content a second time.
        if (yjsProvider.isAuthoritative && ydoc.getXmlFragment('content').length === 0 && modelValue.value) {
            seedDocument(yjsSchema!, modelValue.value);
        }

        useTimeoutFn(() => (loading.value = false), 150);
    };
    yjsProvider.on('sync', onSync);

    const onPromoted = () => {
        if (unref(editor)) syncPenaltyCalculatorData(unref(editor)!);
    };
    yjsProvider.on('promoted', onPromoted);

    const onLoading = (state: boolean) => (loading.value = state);
    yjsProvider.on('loading', onLoading);

    onBeforeUnmount(() => {
        yjsProvider.off('sync', onSync);
        yjsProvider.off('promoted', onPromoted);
        yjsProvider.off('loading', onLoading);
    });
    onMounted(() => {
        if (yjsProvider.isSynced) {
            loading.value = false;
            return;
        }

        yjsProvider.connect();
    });
} else {
    extensions.push(UndoRedo);
}

function hasFileById(files: FileGrpc[] | undefined | null, id: number): boolean {
    if (!files || !id) return false;
    return files.some((f) => f.id === id);
}

function countImages(editor: Editor): number {
    let count = 0;
    editor.state.doc.descendants((node) => {
        if (node.type.name === 'image') count++;
    });
    return count;
}

const disabled = computed(() => props.disabled || loading.value);

function createEmptyDocument(): JSONContent {
    return { type: 'doc', content: [{ type: 'paragraph' }] };
}

function normalizeToJSONContent(value: JSONContent | string | undefined): JSONContent {
    if (!value) return createEmptyDocument();

    let normalized: JSONContent;
    if (typeof value === 'string') {
        normalized = generateJSON(value, [...extensions, ...markRaw(props.extensions)], {
            preserveWhitespace: 'full',
        }) as JSONContent;
    } else {
        normalized = value;
    }

    // An empty JSON document is not valid for the default ProseMirror schema.
    // This can be returned for newly-created records and must be normalized
    // before it reaches the editor or setContent().
    if (normalized.type === 'doc' && (!normalized.content || normalized.content.length === 0)) {
        return createEmptyDocument();
    }

    return normalized;
}

function setEditorContent(value: JSONContent | string | undefined): void {
    const content = props.contentType === 'json' ? normalizeToJSONContent(value) : (value ?? '');
    unref(editor)?.commands.setContent(content, { emitUpdate: true });
}

function hasPenaltyCalculatorNode(editor: Editor): boolean {
    let found = false;
    editor.state.doc.descendants((node) => {
        if (node.type.name === 'penaltyCalculator') {
            found = true;
            return false;
        }
        return true;
    });
    return found;
}

function syncPenaltyCalculatorData(editor: Editor): void {
    if (!documentData.value) return;

    const hasPenaltyBlock = hasPenaltyCalculatorNode(editor);
    if (!hasPenaltyBlock) {
        if (documentData.value.penaltyCalculator) {
            documentData.value.penaltyCalculator = PenaltyCalculatorData.create();
        }
        return;
    }

    if (!documentData.value.penaltyCalculator) {
        if (props.enableCollab && ydoc && yjsProvider && !yjsProvider.isAuthoritative) return;
        documentData.value.penaltyCalculator = toPenaltyCalculatorData(selectedPenalties.value, reduction.value);
    }
}

let fileUploadHandler: undefined | ((files: File[]) => Promise<boolean>) = undefined;

const editor = useEditor({
    // ProseMirror documents must contain at least one block node. Using an
    // empty HTML string here creates `doc: <>` before the real model is loaded.
    content: createEmptyDocument(),
    parseOptions: {
        preserveWhitespace: 'full',
    },
    editorProps: {
        attributes: {
            class: 'prose prose-sm sm:prose-base lg:prose-lg m-5 focus:outline-hidden dark:prose-invert max-w-full break-words',
        },
    },
    editable: !disabled.value,
    extensions: [...extensions, ...markRaw(props.extensions)],
    onCreate: () => {
        if (props.filestoreService && props.filestoreNamespace && fileUploadHandler) {
            unref(editor)?.registerPlugin(imageUploadPlugin(unref(editor)!, fileUploadHandler));
        }
        logger.info('Editor created');
    },
    onUpdate: ({ editor }) => {
        syncPenaltyCalculatorData(editor);

        if (props.contentType === 'html') {
            modelValue.value = editor.getHTML();
            return;
        }

        modelValue.value = editor.getJSON();
    },
});

if (props.filestoreService && props.filestoreNamespace && props.targetId) {
    const { resizeAndUpload } = useFileUploader(props.filestoreService, props.filestoreNamespace, props.targetId);

    fileUploadHandler = async function handleFiles(fs: File[]): Promise<boolean> {
        const result = await uploadImages({
            files: fs,
            uploadOne: resizeAndUpload,
            currentFileCount: countImages(unref(editor)!),
            fileLimit: props.fileLimit,
            fileLimitNotification: {
                title: { key: 'components.partials.tiptap_editor.notifications.file_limit_reached.title', parameters: {} },
                description: {
                    key: 'components.partials.tiptap_editor.notifications.file_limit_reached.content',
                    parameters: {},
                },
            },
            invalidTypeNotification: {
                title: {
                    key: 'components.partials.tiptap_editor.notifications.invalid_file_type_images.title',
                    parameters: {},
                },
                description: {
                    key: 'components.partials.tiptap_editor.notifications.invalid_file_type_images.content',
                    parameters: {},
                },
            },
            onUploaded: (resp) => {
                unref(editor)!
                    .chain()
                    .focus()
                    .setEnhancedImage({ src: resp.url, alt: resp.file?.filePath, fileId: resp.file?.id })
                    .run();

                resp.file && emits('file-uploaded', resp.file);
                files.value?.push(resp.file!);
            },
            onUploadError: (error) => logger.warn('Image resize/upload failed', error),
        });

        return result.ok;
    };
}

// If collaboration is enabled, we don't set the content directly
// as it will be handled by the Yjs provider.
const stopWatch = watch(modelValue, (value) => {
    const editorJSON = unref(editor)?.getJSON();
    if (!editorJSON) return;

    const normalizedValue = normalizeToJSONContent(value);

    const isSame = isSameDoc(editorJSON, normalizedValue, [...extensions, ...markRaw(props.extensions)]);
    if (isSame) return;

    if (props.enableCollab && ydoc && yjsProvider) {
        // If not authoritative, don't set the content
        if (!yjsProvider.isAuthoritative) return;

        seedDocument(yjsSchema!, normalizedValue);

        stopWatch();
    } else {
        unref(editor)?.commands.setContent(normalizedValue, { emitUpdate: false });
    }
});

const emojiItems: EditorEmojiMenuItem[] = gitHubEmojis.filter((emoji) => !emoji.name.startsWith('regional_indicator_'));

const contentRef = useTemplateRef('contentRef');

const openLink = ref<boolean>(false);
const openLinkPopover = refDebounced(openLink, 200);
const anchor = ref({ x: 0, y: 0 });

const selectedLink = ref('');
const selectedAnchor = ref({ x: 0, y: 0 });
const reference = computed(() => ({
    getBoundingClientRect: () =>
        ({
            width: 0,
            height: 0,
            left: selectedAnchor.value.x,
            right: selectedAnchor.value.x,
            top: selectedAnchor.value.y,
            bottom: selectedAnchor.value.y,
            ...selectedAnchor.value,
        }) as DOMRect,
}));

function onClickContent(event: MouseEvent): void {
    if (disabled.value) return;

    let element: HTMLElement | null = event.target as HTMLElement;
    if (element.tagName.toLowerCase() !== 'a' && !element.hasAttribute('href')) {
        element = element.parentElement as HTMLElement;
        if (!element || (element.tagName.toLowerCase() !== 'a' && !element.hasAttribute('href'))) return;
    }
    event.preventDefault();

    selectedAnchor.value = { ...anchor.value };
    selectedLink.value = element.getAttribute('href') || '';
    openLink.value = true;

    element.addEventListener(
        'pointerleave',
        () => {
            openLink.value = false;
        },
        { once: true },
    );
}

watchOnce(contentRef, () => {
    if (!contentRef.value || !contentRef.value.$el) return;

    const element = contentRef.value.$el as HTMLDivElement;
    element.addEventListener('click', onClickContent);
});

const formErrors = inject<Ref<FormError[]> | null>(formErrorsInjectionKey, null);

const error = computed(() => formErrors?.value?.find((error) => error.name && error.name === props.name)?.message);

watch(
    editorSettings,
    () => {
        if (editorSettings.value.showInvisibleCharacters) {
            unref(editor)?.chain().focus().showInvisibleCharacters().run();
        } else {
            unref(editor)?.chain().focus().hideInvisibleCharacters().run();
        }

        if (
            editor.value &&
            typeof editor.value.options.editorProps.attributes === 'object' &&
            'class' in editor.value.options.editorProps.attributes
        ) {
            let c = editor.value.options.editorProps.attributes['class'] || '';
            if (editorSettings.value.focusMode) {
                if (c.includes('editor-focus')) return;

                c += ' editor-focus';
            } else {
                c = c.replace('editor-focus', '').trim();
            }

            unref(editor)!.setOptions({
                editorProps: {
                    attributes: {
                        ...unref(editor)!.options.editorProps.attributes,
                        class: c,
                    },
                },
            });
        }
    },
    { deep: true },
);

const items: EditorSuggestionMenuItem[][] = [
    [
        {
            type: 'label',
            label: t('common.text'),
        },
        {
            kind: 'paragraph',
            label: t('components.partials.tiptap_editor.paragraph'),
            icon: 'i-mdi-format-paragraph',
        },
        {
            kind: 'heading',
            level: 1,
            label: t('components.partials.tiptap_editor.heading_1'),
            icon: 'i-mdi-format-header-1',
        },
        {
            kind: 'heading',
            level: 2,
            label: t('components.partials.tiptap_editor.heading_2'),
            icon: 'i-mdi-format-header-2',
        },
        {
            kind: 'heading',
            level: 3,
            label: t('components.partials.tiptap_editor.heading_3'),
            icon: 'i-mdi-format-header-3',
        },
        {
            kind: 'heading',
            level: 4,
            label: t('components.partials.tiptap_editor.heading_4'),
            icon: 'i-mdi-format-header-4',
        },
    ],
    [
        {
            type: 'label',
            label: t('components.partials.tiptap_editor.lists'),
        },
        {
            kind: 'bulletList',
            label: t('components.partials.tiptap_editor.bullet_list'),
            icon: 'i-mdi-format-list-bulleted',
        },
        {
            kind: 'orderedList',
            label: t('components.partials.tiptap_editor.ordered_list'),
            icon: 'i-mdi-format-list-numbered',
        },
        {
            kind: 'taskList',
            label: t('components.partials.tiptap_editor.task_list'),
            icon: 'i-mdi-format-list-checkbox',
        },
    ],
    [
        {
            type: 'label',
            label: t('components.partials.tiptap_editor.insert'),
        },
        {
            kind: 'blockquote',
            label: t('components.partials.tiptap_editor.block_quote'),
            icon: 'i-mdi-format-quote-open',
        },
        {
            kind: 'codeBlock',
            label: t('components.partials.tiptap_editor.code_block'),
            icon: 'i-mdi-code-block-braces',
        },
        {
            kind: 'horizontalRule',
            label: t('components.partials.tiptap_editor.horizontal_rule'),
            icon: 'i-mdi-minus',
        },
    ],
];

onMounted(() => {
    if (props.enableCollab) return;

    logger.info('Setting initial content for Tiptap editor (collab is disabled)');
    const initialContent = normalizeToJSONContent(modelValue.value);

    unref(editor)?.commands.setContent(initialContent, { emitUpdate: false });
    if (unref(editor)) syncPenaltyCalculatorData(unref(editor)!);
});

onBeforeUnmount(() => {
    if (contentRef.value?.$el) {
        const element = contentRef.value.$el as HTMLDivElement;
        element.removeEventListener('click', onClickContent);
    }
});

onBeforeRouteLeave(() => yjsProvider?.destroy());

defineExpose<{
    editor: typeof editor;
}>({
    editor,
});
</script>

<template>
    <UCard
        class="relative flex min-h-0 flex-1 flex-col overflow-y-hidden"
        :ui="{
            header: 'p-0 sm:px-2 sticky inset-x-0 top-0 z-[1] shrink-0 bg-neutral-100/75 p-0.5 backdrop-blur dark:bg-neutral-800/75',
            body: 'p-0 sm:p-0 overflow-y-auto flex-1 border-x border-neutral-100/75 dark:border-neutral-800/75',
            footer: 'p-0 sm:px-2 sticky inset-x-0 bottom-0 z-[1] flex w-full flex-none justify-between bg-neutral-100 px-1 text-center dark:bg-neutral-800',
        }"
        v-bind="$attrs"
    >
        <template v-if="editor && !hideToolbar" #header>
            <TiptapToolbar
                v-model:files="files"
                :editor="markRaw(editor)"
                :disabled="disabled"
                :disable-images="disableImages"
                :enable-images-job-assets="enableImagesJobAssets"
                :show-penalty-calculator-button="showPenaltyCalculatorButton"
                :history-type="historyType"
                :file-limit="fileLimit"
                :file-upload-handler="fileUploadHandler"
                @update:content="setEditorContent"
            >
                <template #toolbar>
                    <slot name="toolbar" :editor="editor" :disabled="disabled" />
                </template>
            </TiptapToolbar>
        </template>

        <!-- Nuxt UI Editor parts  that work with our wonderful "TiptapEditor" component -->
        <UEditorEmojiMenu v-if="editor && !disabled" :editor="editor" :items="emojiItems" />

        <UEditorDragHandle v-if="editor && !disabled" :editor="editor" />

        <UEditorSuggestionMenu v-if="editor && !disabled" :editor="editor" :items="items" />

        <UPopover
            :open="!disabled && openLinkPopover"
            :reference="reference"
            :content="{ side: 'top', sideOffset: 16, updatePositionStrategy: 'always' }"
        >
            <TiptapEditorContent
                ref="contentRef"
                class="min-h-0 w-full max-w-full min-w-0 flex-1 flex-auto overflow-y-auto px-6 py-2 sm:px-10"
                :class="[
                    wrapperClass,
                    'hover:prose-a:text-blue-500',
                    'dark:hover:prose-a:text-blue-300',
                    'prose-headings:my-0.5',
                    'prose-lead:my-0.5',
                    'prose-h1:my-0.5',
                    'prose-h2:my-0.5',
                    'prose-h3:my-0.5',
                    'prose-h4:my-0.5',
                    'prose-p:my-0.5',
                    'prose-a:my-0.5',
                    'prose-blockquote:my-0.5',
                    'prose-figure:my-0.5',
                    'prose-figcaption:my-0.5',
                    'prose-strong:my-0.5',
                    'prose-em:my-0.5',
                    'prose-kbd:my-0.5',
                    'prose-code:my-0.5',
                    'prose-pre:my-0.5',
                    'prose-ol:my-0.5',
                    'prose-ul:my-0.5',
                    'prose-li:my-0.5',
                    'prose-table:my-0.5',
                    'prose-thead:my-0.5',
                    'prose-tr:my-0.5',
                    'prose-th:my-0.5',
                    'prose-td:my-0.5',
                    'prose-img:my-0.5',
                    'prose-video:my-0.5',
                    'prose-hr:my-0.5',
                ]"
                :editor="editor"
                @pointerleave="openLink = false"
                @pointermove="
                    (ev: PointerEvent) => {
                        anchor.x = ev.clientX;
                        anchor.y = ev.clientY;
                    }
                "
            />

            <template #content>
                <div class="p-2" @pointerenter="openLink = true" @pointerleave="openLink = false">
                    <UButton variant="link" :to="selectedLink" external target="_blank" :label="selectedLink" />
                </div>
            </template>
        </UPopover>

        <template v-if="editor" #footer>
            <div class="flex w-full flex-1 flex-col gap-1">
                <div v-if="error" class="mb-2 flex items-start">
                    <div v-if="typeof error === 'string'" :id="`${$props.name}-error`" class="text-error">{{ error }}</div>
                </div>

                <div class="flex flex-1 flex-row flex-wrap justify-between gap-2">
                    <div class="inline-flex">
                        <template v-if="$slots.footer">
                            <slot name="footer" :saving="saving" />
                        </template>
                        <div v-else-if="saving" class="inline-flex items-center gap-1">
                            <UIcon class="h-4 w-4 animate-spin" name="i-mdi-content-save" />
                            <span>{{ $t('common.save', 2) }}...</span>
                        </div>

                        <div v-if="loading" class="inline-flex items-center gap-1">
                            <UIcon class="size-5 animate-spin" name="i-mdi-refresh" />
                            {{ $t('common.loading') }}
                        </div>
                    </div>

                    <YJSUserPopover v-if="enableCollab && targetId" />

                    <div class="flex items-center justify-end gap-1">
                        {{ unref(editor).storage.characterCount.characters()
                        }}<template v-if="limit && limit > 0"> / {{ limit }}</template>
                        {{ $t('common.chars', unref(editor).storage.characterCount.characters()) }}
                        |
                        {{ unref(editor).storage.characterCount.words() }}
                        {{ $t('common.word', unref(editor).storage.characterCount.words()) }}
                    </div>
                </div>
            </div>
        </template>
    </UCard>
</template>

<style lang="scss">
.ProseMirror {
    > * {
        margin-left: 0.75rem;
    }

    .ProseMirror-widget * {
        margin-top: auto;
    }

    ul,
    ol {
        padding: 0 1rem;
    }
}

/* Tiptap Editor Drag Handle Style */
.tiptap-drag-handle {
    &::after {
        margin-right: 0.1rem;
        width: 1rem;
        height: 1.25rem;
        font-weight: 700;
        background: #0d0d0d10;
        color: #0d0d0d50;
        border-radius: 0.25rem;
    }
}
</style>
