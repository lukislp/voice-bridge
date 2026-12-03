/** The signing credential of the IAM user `PREFIX-APP-edge` (docs/ops/aws-setup.md section 9). */
export interface AwsCredentials {
  accessKeyId: string;
  secretAccessKey: string;
}

/** The raw bindings. Anything may be missing or of the wrong type: nothing is trusted yet. */
export interface CredentialInputs {
  /** `AWS_CREDENTIALS`: JSON `{"access_key_id": "...", "secret_access_key": "..."}`. */
  combined: unknown;
  /** Names of legacy secrets (`AWS_ACCESS_KEY_ID`, ...) that are present. Any one is an error. */
  legacyPresent: readonly string[];
}

export type CredentialSelection = { ok: true; credentials: AwsCredentials } | { ok: false; problems: string[] };

const ACCESS_KEY_ID = /^[A-Z0-9]{16,128}$/;
const MIN_SECRET_LENGTH = 16;
const MEMBERS = ["access_key_id", "secret_access_key"] as const;

export function isAccessKeyId(value: unknown): value is string {
  return typeof value === "string" && ACCESS_KEY_ID.test(value);
}

export function isSecretAccessKey(value: unknown): value is string {
  return typeof value === "string" && value.length >= MIN_SECRET_LENGTH;
}

function occurrences(text: string, member: string): number {
  return text.split(`"${member}"`).length - 1;
}

/**
 * Reads the combined secret. Every failure gives a fixed text: a message built from the parser's
 * error or from the value could carry part of the secret into an exception.
 */
function parseCombined(raw: unknown): CredentialSelection {
  const malformed = (why: string): CredentialSelection => ({
    ok: false,
    problems: [`secret AWS_CREDENTIALS is malformed (${why})`],
  });
  if (typeof raw !== "string") {
    return malformed("not a string");
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return malformed("not one JSON object");
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return malformed("not one JSON object");
  }
  const members = parsed as Record<string, unknown>;
  if (Object.keys(members).some((name) => !(MEMBERS as readonly string[]).includes(name))) {
    return malformed("unexpected member");
  }
  // JSON.parse keeps the last of two equal members; a repeated one is refused instead.
  if (MEMBERS.some((name) => occurrences(raw, name) > 1)) {
    return malformed("repeated member");
  }
  const { access_key_id: accessKeyId, secret_access_key: secretAccessKey } = members;
  if (!isAccessKeyId(accessKeyId)) {
    return malformed("access_key_id is missing or not an access key id");
  }
  if (!isSecretAccessKey(secretAccessKey)) {
    return malformed("secret_access_key is missing or too short");
  }
  return { ok: true, credentials: { accessKeyId, secretAccessKey } };
}

/**
 * Picks the signing credential. Only `AWS_CREDENTIALS` is accepted. This Worker is new, so there is
 * no legacy pair to fall back to; a leftover legacy secret is refused (fail closed) rather than
 * ignored, because it would mean the deployment is not what the runbook describes.
 */
export function selectCredentials(inputs: CredentialInputs): CredentialSelection {
  if (inputs.legacyPresent.length > 0) {
    return {
      ok: false,
      problems: inputs.legacyPresent.map((name) => `legacy secret ${name} must not be set; use AWS_CREDENTIALS only`),
    };
  }
  if (inputs.combined === undefined) {
    return { ok: false, problems: ["secret AWS_CREDENTIALS is missing"] };
  }
  return parseCombined(inputs.combined);
}
