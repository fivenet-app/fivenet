import { mountSuspended } from '@nuxt/test-utils/runtime';
import { describe, expect, it } from 'vitest';
import { defineComponent } from 'vue';
import IconSelectMenu from '~/components/partials/IconSelectMenu.vue';

const SelectStub = defineComponent({ template: '<div><slot /></div>' });
const IconStub = defineComponent({
    props: { name: { type: String, default: '' } },
    template: '<span :data-icon="name" />',
});

async function mountIconSelect(props: { modelValue?: string; fallbackIconName?: string }) {
    return mountSuspended(IconSelectMenu, {
        props,
        global: { stubs: { ClientOnly: SelectStub, USelectMenu: SelectStub, UIcon: IconStub } },
    });
}

describe('IconSelectMenu fallback icon', () => {
    it('shows the global fallback when there is no selection', async () => {
        const wrapper = await mountIconSelect({});
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-map-marker-question');
    });

    it('uses the supplied fallback until an icon is selected', async () => {
        const wrapper = await mountIconSelect({ fallbackIconName: 'ShapeIcon' });
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-shape');
        await wrapper.setProps({ modelValue: '' });
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-shape');
        await wrapper.setProps({ modelValue: 'FileOutlineIcon' });
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-file-outline');
    });
});
