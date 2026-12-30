import { readFileSync } from 'node:fs';
import ts from '../node_modules/typescript/lib/typescript.js';

function codeLines(path) {
  const text = readFileSync(path, 'utf8');
  const kind = path.endsWith('tsx')
    ? ts.ScriptKind.TSX
    : path.endsWith('jsx')
      ? ts.ScriptKind.JSX
      : path.endsWith('ts')
        ? ts.ScriptKind.TS
        : ts.ScriptKind.JS;
  const source = ts.createSourceFile(path, text, ts.ScriptTarget.Latest, false, kind);
  const error = source.parseDiagnostics[0];
  if (error) {
    const { line, character } = source.getLineAndCharacterOfPosition(error.start);
    const message = ts.flattenDiagnosticMessageText(error.messageText, '\n');
    throw new Error(`${path}:${line + 1}:${character + 1}: ${message}`);
  }

  // Git counts LF only. Preserve newlines in trivia and every line of multiline tokens.
  const lines = [false];
  let offset = 0;
  function visit(node) {
    if (ts.isJSDoc(node)) return;
    if (!ts.isToken(node)) {
      for (const child of node.getChildren(source)) visit(child);
      return;
    }
    const start = ts.isJsxText(node) ? node.pos : node.getStart(source);
    for (; offset < start; offset++) {
      if (text[offset] === '\n') lines.push(false);
    }
    for (; offset < node.end; offset++) {
      if (text[offset] === '\n') lines.push(false);
      else if (text[offset].trim()) lines[lines.length - 1] = true;
    }
  }
  visit(source);
  return lines;
}

try {
  const paths = JSON.parse(readFileSync(0, 'utf8'));
  console.log(JSON.stringify(paths.map(codeLines)));
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
