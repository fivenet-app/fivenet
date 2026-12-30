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
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-help');
    });

    it('uses the supplied fallback until an icon is selected', async () => {
        const wrapper = await mountIconSelect({ fallbackIconName: 'MapMarkerIcon' });
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-map-marker');
        await wrapper.setProps({ modelValue: '' });
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-map-marker');
        await wrapper.setProps({ modelValue: 'FileOutlineIcon' });
        expect(wrapper.find('[data-icon]').attributes('data-icon')).toBe('i-mdi-file-outline');
    });

    it('labels both dynamic and component icon names without their prefixes or suffixes', async () => {
        const wrapper = await mountIconSelect({ modelValue: 'i-mdi-help' });
        expect(wrapper.text()).toContain('Help');
        expect(wrapper.text()).not.toContain('Mdi');

        await wrapper.setProps({ modelValue: 'MapMarkerDownIcon' });
        expect(wrapper.text()).toContain('Map Marker Down');
    });
});
