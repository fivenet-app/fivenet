import type { FormErrorEvent } from '@nuxt/ui';
import type { z } from 'zod';

/** Maps validation paths to any navigable form container (tabs, sections, or drawers). */
export function useFormNavigation(
    schema: z.ZodType,
    state: () => unknown,
    paths: Record<string, string>,
    navigate: (container: string) => Promise<unknown> | unknown,
) {
    const submitted = ref(false);
    function containerFor(path: string): string | undefined {
        return Object.keys(paths)
            .filter((key) => path === key || path.startsWith(`${key}.`))
            .sort((a, b) => b.length - a.length)
            .map((key) => paths[key])[0];
    }
    const invalidContainers = computed(() => {
        if (!submitted.value) return new Set<string>();
        const result = schema.safeParse(state());
        if (result.success) return new Set<string>();
        return new Set(
            result.error.issues.map((issue) => containerFor(issue.path.join('.'))).filter((value): value is string => !!value),
        );
    });
    async function onError(event: FormErrorEvent): Promise<void> {
        submitted.value = true;
        const error = event.errors[0];
        if (!error) return;
        const container = containerFor(error.name ?? '');
        if (container) await navigate(container);
        await nextTick();
        let element = error.id ? document.getElementById(error.id) : null;
        if (!element && error.name) {
            let path = error.name;
            while (path && !element) {
                element = document.querySelector(`[name="${CSS.escape(path)}"]`);
                path = path.includes('.') ? path.slice(0, path.lastIndexOf('.')) : '';
            }
        }
        const focusable = element?.matches('input, textarea, select, button, [tabindex]')
            ? element
            : element?.querySelector<HTMLElement>('input, textarea, select, button, [tabindex]');
        (focusable as HTMLElement | null)?.focus();
    }
    return { invalidContainers, onError };
}
