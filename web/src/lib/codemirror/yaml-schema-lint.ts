import type { ErrorObject, ValidateFunction } from "ajv";
import type { Diagnostic } from "@codemirror/lint";
import type { Dictionary } from "$lib/i18n";
import { pointerParse } from "@hyperjump/json-pointer";
import {
  isMap,
  isPair,
  isScalar,
  isSeq,
  parseDocument,
  type Pair,
  type ParsedNode,
} from "yaml";

export type Range = {
  from: number;
  to: number;
};

export type YamlSchemaDiagnosticsResult = {
  diagnostics: Diagnostic[];
  hasDocument: boolean;
  hasSyntaxErrors: boolean;
};

export function yamlSchemaDiagnostics(
  source: string,
  validator: ValidateFunction,
  messages: Dictionary["editorDiagnostics"],
): YamlSchemaDiagnosticsResult {
  const diagnostics: Diagnostic[] = [];
  const document = parseDocument(source, {
    prettyErrors: false,
    strict: false,
    uniqueKeys: false,
  });

  for (const error of document.errors) {
    diagnostics.push({
      ...rangeFromPositions(source, error.pos?.[0], error.pos?.[1]),
      severity: "error",
      message: messages.yamlSyntax,
    });
  }

  if (document.errors.length > 0 || document.contents == null) {
    return {
      diagnostics,
      hasDocument: document.contents != null,
      hasSyntaxErrors: document.errors.length > 0,
    };
  }

  const valid = validator(document.toJS());
  if (!valid && validator.errors) {
    for (const error of validator.errors) {
      diagnostics.push(
        diagnosticFromSchemaError(source, document.contents, error, messages),
      );
    }
  }

  return { diagnostics, hasDocument: true, hasSyntaxErrors: false };
}

function diagnosticFromSchemaError(
  source: string,
  root: ParsedNode | null,
  error: ErrorObject,
  messages: Dictionary["editorDiagnostics"],
): Diagnostic {
  const range = rangeForSchemaError(source, root, error);

  return {
    ...range,
    severity: "error",
    message: formatSchemaError(error, messages),
  };
}

function formatSchemaError(
  error: ErrorObject,
  messages: Dictionary["editorDiagnostics"],
) {
  const { keyword, params, instancePath } = error;
  if (keyword === "required" && typeof params.missingProperty === "string") {
    return messages.missingProperty.replace(
      "{name}",
      () => params.missingProperty,
    );
  }
  if (
    keyword === "additionalProperties" &&
    typeof params.additionalProperty === "string"
  ) {
    return messages.unknownProperty.replace(
      "{name}",
      () => params.additionalProperty,
    );
  }

  const message =
    keyword === "enum" && Array.isArray(params.allowedValues)
      ? messages.allowedValues.replace("{values}", () =>
          params.allowedValues
            .map((value: unknown) => `\`${String(value)}\``)
            .join(", "),
        )
      : keyword === "minLength" && params.limit === 1
        ? messages.notEmpty
        : keyword === "minItems" && typeof params.limit === "number"
          ? messages.minItems.replace("{count}", String(params.limit))
          : keyword === "uniqueItems"
            ? messages.uniqueItems
            : keyword === "oneOf"
              ? messages.oneShape
              : keyword === "type" && typeof params.type === "string"
                ? messages.expectedType.replace("{type}", () => params.type)
                : messages.invalidValue;
  return instancePath ? `${instancePath}: ${message}` : message;
}

function rangeForSchemaError(
  source: string,
  root: ParsedNode | null,
  error: ErrorObject,
): Range {
  const pathSegments = pointerParse(error.instancePath);

  if (error.keyword === "additionalProperties" && root) {
    const parentNode = nodeAtPath(root, pathSegments);
    const invalidKey = error.params.additionalProperty;

    if (typeof invalidKey === "string") {
      const pair = pairForKey(parentNode, invalidKey);
      const pairRange = rangeFromNode(source, pair?.key ?? pair);
      if (pairRange) {
        return pairRange;
      }
    }
  }

  const node = root ? nodeAtPath(root, pathSegments) : null;
  const nodeRange = rangeFromNode(source, node);
  if (nodeRange) {
    return nodeRange;
  }

  if (error.keyword === "required" && pathSegments.length > 0 && root) {
    const parentNode = nodeAtPath(root, pathSegments.slice(0, -1));
    const parentRange = rangeFromNode(source, parentNode);
    if (parentRange) {
      return parentRange;
    }
  }

  return { from: 0, to: Math.min(source.length, 1) };
}

function nodeAtPath(
  root: ParsedNode | null,
  pathSegments: string[],
): ParsedNode | Pair | null {
  let current: ParsedNode | Pair | null = root;

  for (const segment of pathSegments) {
    if (!current) {
      return null;
    }

    if (isPair(current)) {
      current = current.value as ParsedNode | null;
    }

    if (isMap(current)) {
      const pair = pairForKey(current, segment);
      current = (pair?.value ?? pair) as ParsedNode | Pair | null;
      continue;
    }

    if (isSeq(current)) {
      const index = Number(segment);
      if (!Number.isInteger(index)) {
        return null;
      }

      current = (current.items[index] ?? null) as ParsedNode | null;
      continue;
    }

    return null;
  }

  return current;
}

function pairForKey(node: unknown, key: string): Pair | null {
  if (!isMap(node)) {
    return null;
  }

  for (const item of node.items) {
    if (!isPair(item)) {
      continue;
    }

    if (scalarValue(item.key) === key) {
      return item;
    }
  }

  return null;
}

function scalarValue(node: unknown): string | null {
  if (isScalar(node)) {
    return node.value == null ? "" : String(node.value);
  }

  return null;
}

function rangeFromNode(source: string, node: unknown): Range | null {
  if (!node || typeof node !== "object" || !("range" in node)) {
    return null;
  }

  const range = (node as { range?: [number, number, number?] }).range;
  if (!range) {
    return null;
  }

  const [from, to] = range;
  if (typeof from !== "number" || typeof to !== "number") {
    return null;
  }

  return rangeFromPositions(source, from, to);
}

function rangeFromPositions(
  source: string,
  start?: number,
  end?: number,
): Range {
  const safeStart = typeof start === "number" ? Math.max(0, start) : 0;
  const safeEnd =
    typeof end === "number" ? Math.max(safeStart + 1, end) : safeStart + 1;
  const upperBound = source.length > 0 ? source.length : safeEnd;

  return {
    from: Math.min(safeStart, upperBound - (upperBound > 0 ? 1 : 0)),
    to: Math.min(Math.max(safeStart + 1, safeEnd), Math.max(upperBound, 1)),
  };
}
