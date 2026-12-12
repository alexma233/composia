import { assertEquals } from "jsr:@std/assert@1.0.19";
import { parseManualImageTag } from "./image-update-selection.ts";

Deno.test(
  "parseManualImageTag accepts a blank value or one valid Docker tag",
  () => {
    assertEquals(parseManualImageTag("  "), undefined);
    assertEquals(parseManualImageTag(" api = release-2.0_rc1 "), {
      imageName: "api",
      targetTag: "release-2.0_rc1",
    });
    for (const malformed of [
      "api",
      "=good",
      "api=",
      "api=x=y",
      "api=bad tag",
      "api=.bad",
      "api=sha:bad",
      `api=${"a".repeat(129)}`,
    ]) {
      assertEquals(parseManualImageTag(malformed), null, malformed);
    }
  },
);
