// Builds the vendored Umami tracker into a single IIFE at dist/script.js.
//
// The upstream rollup config substitutes two build-time constants with the
// @rollup/plugin-replace plugin. esbuild has no equivalent for string-literal
// replacement, so we copy the sources, do the substitution on the copy, and
// then bundle with esbuild.
//
// Usage: node build.mjs   (or: pnpm run build)

import { build } from 'esbuild';
import { cp, mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const root = path.dirname(fileURLToPath(import.meta.url));
const srcDir = path.join(root, 'src');
const buildDir = path.join(root, '.build');
const outFile = path.join(root, 'dist', 'script.js');

const COLLECT_API_HOST = '';          // same origin as the script
const COLLECT_API_ENDPOINT = '/api/send';

async function main() {
  await rm(buildDir, { recursive: true, force: true });
  await mkdir(buildDir, { recursive: true });
  await mkdir(path.join(root, 'dist'), { recursive: true });

  for (const entry of await readdir(srcDir)) {
    await cp(path.join(srcDir, entry), path.join(buildDir, entry));
  }

  const entryFile = path.join(buildDir, 'index.ts');
  let source = await readFile(entryFile, 'utf8');
  source = source
    .replaceAll('__COLLECT_API_HOST__', COLLECT_API_HOST)
    .replaceAll('__COLLECT_API_ENDPOINT__', COLLECT_API_ENDPOINT);
  await writeFile(entryFile, source, 'utf8');

  await build({
    entryPoints: [entryFile],
    outfile: outFile,
    bundle: true,
    format: 'iife',
    target: ['es2020'],
    minify: true,
    legalComments: 'none',
    banner: {
      js: '/*! Umami tracker v3.5.1 | MIT | https://github.com/umami-software/umami/tree/v3.5.1/src/tracker */',
    },
  });

  const { size } = await import('node:fs/promises').then(fs => fs.stat(outFile));
  console.log(`built ${path.relative(root, outFile)} (${size} bytes)`);
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
