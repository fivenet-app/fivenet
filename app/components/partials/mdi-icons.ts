import { titleCase } from 'scule';
import mdiIconNames from './mdi-icon-names.json';

// Share the picker items across component instances instead of rebuilding them on each mount.
export const availableIcons = mdiIconNames.map((name) => ({
    name: `i-mdi-${name}`,
    label: titleCase(name),
}));
