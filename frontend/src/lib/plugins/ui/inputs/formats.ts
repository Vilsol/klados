// The text formats of PLUGIN_UI.md 4.8.2, as Kubernetes checks them. A format
// this renderer does not know is left to the host.

const LABEL = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
const NAME = /^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$/;

function label(v: string): string | undefined {
  if (v.length > 63) {
    return `At most 63 characters; this has ${v.length}.`;
  }
  return LABEL.test(v) ? undefined : "Use lowercase letters, digits and “-”, starting and ending with a letter or digit.";
}

function subdomain(v: string): string | undefined {
  if (v.length > 253) {
    return `At most 253 characters; this has ${v.length}.`;
  }
  return v.split(".").every((p) => LABEL.test(p))
    ? undefined
    : "Use lowercase letters, digits, “-” and “.”; each part starts and ends with a letter or digit.";
}

function qualified(v: string): string | undefined {
  if (v.length > 63) {
    return `At most 63 characters; this has ${v.length}.`;
  }
  return NAME.test(v) ? undefined : "Use letters, digits, “-”, “_” and “.”, starting and ending with a letter or digit.";
}

function labelKey(v: string): string | undefined {
  const parts = v.split("/");
  if (parts.length > 2) {
    return "Use at most one “/”, between an optional prefix and the name.";
  }
  if (parts.length === 2) {
    const p = subdomain(parts[0] as string);
    if (p) {
      return `The prefix before “/” is not a DNS name. ${p}`;
    }
  }
  return qualified(parts.at(-1) as string);
}

const CHECKS: Record<string, (v: string) => string | undefined> = {
  dns1123Label: label,
  dns1123Subdomain: subdomain,
  labelKey,
  labelValue: (v) => (v === "" ? undefined : qualified(v)),
  email: (v) => (/^[^\s@]+@[^\s@]+$/.test(v) ? undefined : "Not an email address."),
  url: (v) => (/^[a-z][a-z0-9+.-]*:\/\/[^\s/?#]+\S*$/i.test(v) ? undefined : "Not a full URL, such as https://example.com."),
};

/** Why value is not in the format, or undefined when it is or the format is not known here. */
export function formatProblem(format: string | undefined, value: string): string | undefined {
  return format && Object.hasOwn(CHECKS, format) ? CHECKS[format]?.(value) : undefined;
}
