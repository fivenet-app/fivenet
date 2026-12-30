// Keep the icon picker in sync with @iconify-json/mdi during installation.
import { writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const icons = require('@iconify-json/mdi/icons.json');
const names = [...Object.keys(icons.icons), ...Object.keys(icons.aliases ?? {})].sort();
await writeFile(new URL('../../app/components/partials/mdi-icon-names.json', import.meta.url), `${JSON.stringify(names)}\n`);
