import Ajv, { type ValidateFunction } from "ajv";
import type { Diagnostic } from "@codemirror/lint";

import type { Dictionary } from "$lib/i18n";
import composiaMetaSchema from "$lib/schemas/composia-meta.json";
import { yamlSchemaDiagnostics } from "$lib/codemirror/yaml-schema-lint";

const validator = createComposiaMetaValidator();

export function composiaMetaLinter(messages: Dictionary["editorDiagnostics"]) {
  return (view: { state: { doc: { toString(): string } } }): Diagnostic[] => {
    return yamlSchemaDiagnostics(
      view.state.doc.toString(),
      validator,
      messages,
    ).diagnostics;
  };
}

function createComposiaMetaValidator(): ValidateFunction {
  const ajv = new Ajv({
    allErrors: true,
    allowUnionTypes: true,
    strict: false,
    validateSchema: false,
  });

  return ajv.compile(composiaMetaSchema);
}
