<script setup lang="ts">
import { NodeViewWrapper, type NodeViewProps } from '@tiptap/vue-3';
import { onBeforeUnmount, onMounted, ref } from 'vue';

const props = defineProps<NodeViewProps>();
const editable = ref(props.editor.isEditable);

function syncEditable() {
    editable.value = props.editor.isEditable;
}

onMounted(() => {
    syncEditable();
    props.editor.on('update', syncEditable);
});

onBeforeUnmount(() => props.editor.off('update', syncEditable));

function updateChecked(checked: boolean | 'indeterminate') {
    if (!editable.value || checked === 'indeterminate') return;

    props.updateAttributes({ checked });
}
</script>

<template>
    <NodeViewWrapper as="span" class="pr-0 pl-px align-text-bottom">
        <UCheckbox
            as="span"
            contenteditable="false"
            :model-value="Boolean(node.attrs.checked)"
            :disabled="!editable"
            :ui="{
                root: '!opacity-100 !inline-block',
                container: '!h-[1em] inline-flex',
                base: '!size-[1em]',
                icon: '!size-[0.875em]',
            }"
            @mousedown.stop.prevent
            @update:model-value="updateChecked"
        />
        <span aria-hidden="true" class="inline-block w-px overflow-hidden text-[0]" contenteditable="false">&nbsp;</span>
    </NodeViewWrapper>
</template>
