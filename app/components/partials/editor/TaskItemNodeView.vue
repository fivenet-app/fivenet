<script setup lang="ts">
import { NodeViewContent, NodeViewWrapper, type NodeViewProps } from '@tiptap/vue-3';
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

onBeforeUnmount(() => {
    props.editor.off('update', syncEditable);
});

function updateChecked(checked: boolean | 'indeterminate') {
    if (!editable.value || checked === 'indeterminate') return;

    props.updateAttributes({ checked });
}
</script>

<template>
    <NodeViewWrapper as="li" data-type="taskItem">
        <UCheckbox
            as="span"
            contenteditable="false"
            :model-value="Boolean(node.attrs.checked)"
            :disabled="!editable"
            :ui="{ root: '!opacity-100 mr-2 shrink-0', container: 'inline-flex' }"
            @mousedown.stop.prevent
            @update:model-value="updateChecked"
        />
        <NodeViewContent as="div" />
    </NodeViewWrapper>
</template>
