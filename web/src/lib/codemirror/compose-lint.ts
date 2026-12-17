import Ajv, { type ValidateFunction } from "ajv";
import type { Diagnostic } from "@codemirror/lint";

import type { Dictionary } from "$lib/i18n";
import composeSchema from "$lib/schemas/compose-spec.json";

import { collectEnvDefinitions, isEnvFilePath } from "$lib/codemirror/env-lint";
import { yamlSchemaDiagnostics } from "$lib/codemirror/yaml-schema-lint";

const interpolationPattern =
  /\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(:-|-|:\?|\?|:\+|\+)([^}]*))?\}/g;

const validator = createComposeValidator();

export function composeLinter(
  filePath: string,
  relatedFiles: Record<string, string>,
  messages: Dictionary["editorDiagnostics"],
) {
  return (view: { state: { doc: { toString(): string } } }): Diagnostic[] => {
    const source = view.state.doc.toString();
    return validateComposeDocument(source, filePath, relatedFiles, messages);
  };
}

function validateComposeDocument(
  source: string,
  filePath: string,
  relatedFiles: Record<string, string>,
  messages: Dictionary["editorDiagnostics"],
): Diagnostic[] {
  const schemaResult = yamlSchemaDiagnostics(source, validator, messages);
  const diagnostics = [...schemaResult.diagnostics];

  if (schemaResult.hasSyntaxErrors || !schemaResult.hasDocument) {
    return diagnostics;
  }

  diagnostics.push(
    ...composeInterpolationDiagnostics(
      source,
      filePath,
      relatedFiles,
      messages,
    ),
  );
  return diagnostics;
}

function createComposeValidator(): ValidateFunction {
  const ajv = new Ajv({
    allErrors: true,
    allowUnionTypes: true,
    strict: false,
    validateSchema: false,
  });

  return ajv.compile(composeSchema);
}

function composeInterpolationDiagnostics(
  source: string,
  filePath: string,
  relatedFiles: Record<string, string>,
  messages: Dictionary["editorDiagnostics"],
): Diagnostic[] {
  const availableVariables = availableEnvVariables(
    filePath,
    relatedFiles,
    messages,
  );
  if (availableVariables.size === 0) {
    return [];
  }

  const diagnostics: Diagnostic[] = [];

  for (const match of source.matchAll(interpolationPattern)) {
    const variableName = match[1];
    const operator = match[2] ?? "";
    const index = match.index ?? 0;

    if (
      !requiresExistingVariable(operator) ||
      availableVariables.has(variableName)
    ) {
      continue;
    }

    diagnostics.push({
      from: index,
      to: index + match[0].length,
      severity: "warning",
      message: messages.composeMissingVariable.replace(
        "{name}",
        () => variableName,
      ),
    });
  }

  return diagnostics;
}

function availableEnvVariables(
  filePath: string,
  relatedFiles: Record<string, string>,
  messages: Dictionary["editorDiagnostics"],
): Set<string> {
  const composeDirectory = directoryName(filePath);
  const variables = new Set<string>();

  for (const [relatedPath, content] of Object.entries(relatedFiles)) {
    if (
      !isEnvFilePath(relatedPath) ||
      directoryName(relatedPath) !== composeDirectory
    ) {
      continue;
    }

    for (const definition of collectEnvDefinitions(content, messages)
      .definitions) {
      variables.add(definition.key);
    }
  }

  return variables;
}

function requiresExistingVariable(operator: string): boolean {
  return operator === "" || operator === "?" || operator === ":?";
}

function directoryName(filePath: string): string {
  const lastSlash = filePath.lastIndexOf("/");
  return lastSlash >= 0 ? filePath.slice(0, lastSlash) : "";
}
