# Form design

## State and validation

- Use Nuxt UI `UForm` and `UFormField`, reactive state, and a Zod schema.
- Match field names to schema paths, including nested fields. Show localized, accessible labels and errors next to controls.

```vue
<script setup lang="ts">
import { z } from 'zod';

const schema = z.object({ title: z.string().min(3) });
const state = reactive({ title: '' });
</script>

<template>
    <UForm :schema="schema" :state="state" @submit="submit">
        <UFormField name="title" :label="$t('common.title')" required>
            <UInput v-model="state.title" />
        </UFormField>
        <UButton type="submit" :loading="isSubmitting" :disabled="!canSubmit">
            {{ $t('common.save') }}
        </UButton>
    </UForm>
</template>
```

## Saving and unsaved changes

- Guard asynchronous saves with `useSubmitGuard`. Handle server errors without discarding edits.
- Use `useSnapshotChanges` for unsaved edits; include changes outside the form state, such as pending uploads, with its `dirty` option.
- Establish the initial snapshot after loading data. Synchronize it after a successful save, not after validation or a failed save.
- Use `confirmLeave` when closing a modal or drawer with unsaved edits. Route and browser-leave handling is provided by the composable.

```ts
const { hasUnsavedChanges, confirmLeave, syncSnapshot } = useSnapshotChanges(state, {
    dirty: computed(() => pendingUpload.value !== undefined),
});

const { submit, isSubmitting, canSubmit } = useSubmitGuard(async (event: FormSubmitEvent<Schema>) => {
    await save(event.data);
    pendingUpload.value = undefined;
    syncSnapshot();
});

// After loading the initial data into state:
syncSnapshot();
```

## Tabs, sections, and drawers

- Map schema paths to containers with `useFormNavigation`; nested paths such as `access.jobs` can share a mapping for `access`.
- Connect `onError` to `UForm` and show an error indicator on each container in `invalidContainers`.
- On failed submission, open the first invalid field's container and focus the field after rendering. Do not navigate while the user is editing.

```ts
const selectedTab = ref('details');
const { invalidContainers, onError } = useFormNavigation(
    schema,
    () => state,
    { title: 'details', access: 'access' },
    (tab) => { selectedTab.value = tab; },
);
```

```vue
<UForm :schema="schema" :state="state" @submit="submit" @error="onError">
    <UTabs v-model="selectedTab" :items="[
        { label: invalidContainers.has('details') ? `${$t('common.details')} (${$t('common.form_validation_error')})` : $t('common.details'), value: 'details', icon: invalidContainers.has('details') ? 'i-mdi-alert-circle' : 'i-mdi-information-outline' },
        { label: invalidContainers.has('access') ? `${$t('common.access')} (${$t('common.form_validation_error')})` : $t('common.access'), value: 'access', icon: invalidContainers.has('access') ? 'i-mdi-alert-circle' : 'i-mdi-key' },
    ]">
        <!-- Form fields go in the corresponding tab slots. -->
    </UTabs>
</UForm>
```

- Give error indicators an accessible text label as well as an icon.

## Warnings and tests

- Treat possible loss of access as a warning, separate from validation. On submission, open the access section and request confirmation; cancellation must preserve edits and leave that section open.
- Test validation, navigation and focus, save failures, and unsaved-change handling where relevant.
