import { defineEnvVars } from "@sveltejs/kit/env";
import { optional, string } from "valibot";

const optionalString = { schema: optional(string()) };

export const variables = defineEnvVars({
  WEB_BROWSER_CONTROLLER_ADDR: optionalString,
  WEB_CONTROLLER_ACCESS_TOKEN: optionalString,
  WEB_CONTROLLER_ADDR: optionalString,
  WEB_CONTROLLER_HEADERS: optionalString,
  WEB_CONTROLLER_HEADERS_FILE: optionalString,
  WEB_LOGIN_PASSWORD_HASH: optionalString,
  WEB_LOGIN_USERNAME: optionalString,
  WEB_SESSION_SECRET: optionalString,
});
