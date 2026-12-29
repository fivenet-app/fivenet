import type { FormErrorEvent } from '@nuxt/ui';
import { describe, expect, it, vi } from 'vitest';
import { reactive } from 'vue';
import { z } from 'zod';
import { useFormNavigation } from './useFormNavigation';

describe('useFormNavigation', () => {
    it('marks all invalid containers and navigates only on submission', async () => {
        const state = reactive({ title: '', access: { jobs: '' } });
        const schema = z.object({ title: z.string().min(1), access: z.object({ jobs: z.string().min(1) }) });
        const navigate = vi.fn();
        const { invalidContainers, onError } = useFormNavigation(
            schema,
            () => state,
            { title: 'details', access: 'access' },
            navigate,
        );
        expect(invalidContainers.value.size).toBe(0);
        expect(navigate).not.toHaveBeenCalled();
        await onError({ errors: [{ name: 'access.jobs', message: 'Required' }] } as FormErrorEvent);
        expect(navigate).toHaveBeenCalledWith('access');
        expect([...invalidContainers.value]).toEqual(['details', 'access']);
        state.access.jobs = 'valid';
        expect([...invalidContainers.value]).toEqual(['details']);
        expect(navigate).toHaveBeenCalledTimes(1);
    });

    it('focuses a field after its container has been opened', async () => {
        const navigate = vi.fn(async () => {
            const input = document.createElement('input');
            input.id = 'test-validation-field';
            document.body.append(input);
        });
        const { onError } = useFormNavigation(
            z.object({ title: z.string().min(1) }),
            () => ({ title: '' }),
            { title: 'details' },
            navigate,
        );
        await onError({ errors: [{ name: 'title', id: 'test-validation-field', message: 'Required' }] } as FormErrorEvent);
        expect(document.activeElement?.id).toBe('test-validation-field');
        document.getElementById('test-validation-field')?.remove();
    });
});
