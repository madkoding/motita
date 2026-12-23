// What to say, and what to offer, when the gateway could not read a repository. The gateway answers
// with a code for the failures a person can put right (see cloneerror.go); the rest come as they are.
import { t, tf } from "./i18n";
import type { GitConnectRequest } from "./appTypes";

// CloneRefusal is the gateway's answer to a repository it could not read.
export interface CloneRefusal {
  error?: string;
  code?: string;
  // The id of the host to connect, when the gateway knows it.
  service?: string;
  // The kind and address to connect a server of the person's own with.
  kind?: string;
  host?: string;
  // The command that puts it right.
  command?: string;
}

const AUTH_REQUIRED = "git_auth_required";

// cloneMessage is the refusal in the reader's language, or "" when the gateway gave no reason.
export function cloneMessage(r: CloneRefusal): string {
  const vars = { host: r.host ?? "", command: r.command ?? "" };
  switch (r.code) {
    case AUTH_REQUIRED:
      return t(
        "This repository needs a login that git does not have on this computer. Connect its server and it is tried again.",
      );
    case "git_ssh_key":
      return tf(
        "{host} does not let this computer's SSH key read this repository. Add its public key to your account there, or use the https:// address.",
        vars,
      );
    case "git_host_key":
      return tf(
        "This computer has never connected to {host}, so ssh does not trust it yet. Run this once in its terminal, check the key it shows and accept it, then try again: {command}",
        vars,
      );
    case "git_host_key_changed":
      return tf(
        "{host} is not the server ssh knew by that name. If it was reinstalled, forget the old key with this command and try again: {command}",
        vars,
      );
    case "git_certificate":
      return tf(
        "This computer does not trust the certificate of {host}. Tell git which authority signed it and try again: {command}",
        vars,
      );
    default:
      return r.error ?? "";
  }
}

// connectionFor is the host to connect before trying again, or null when no login would help.
export function connectionFor(r: CloneRefusal): GitConnectRequest | null {
  if (r.code !== AUTH_REQUIRED) {
    return null;
  }
  if (r.service) {
    return { service: r.service };
  }
  if (r.kind && r.host) {
    return { selfHosted: { kind: r.kind, host: r.host } };
  }
  return {};
}

// CloneError is a refusal as an error, with what was refused.
export class CloneError extends Error {
  refusal: CloneRefusal;
  constructor(refusal: CloneRefusal, status: number) {
    super(cloneMessage(refusal) || "HTTP " + status);
    this.refusal = refusal;
  }
}
