// Fails when any file under src/ calls the console. The Worker keeps no log line: what it printed
// would reach Workers Logs, tail sessions or a debugger, and a request carries addresses, codes and a
// client secret. ESLint (`no-console`) and test/architecture.test.ts say the same; this script is the
// one named `check:logs` and runs in CI next to the wrangler settings check.

import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";

function* sourceFiles(directory) {
  for (const entry of readdirSync(directory, { withFileTypes: true })) {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) {
      yield* sourceFiles(path);
    } else if (/\.(?:ts|mts|js|mjs)$/.test(entry.name)) {
      yield path;
    }
  }
}

const problems = [];
for (const file of sourceFiles("src")) {
  if (/\bconsole\s*[.[]/.test(readFileSync(file, "utf8"))) {
    problems.push(`${file} uses the console`);
  }
}
if (problems.length === 0) {
  process.stdout.write("OK: no console use under src/\n");
} else {
  process.stdout.write(problems.map((problem) => `FAIL: ${problem}\n`).join(""));
  process.exit(1);
}
