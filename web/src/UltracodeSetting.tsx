import { useCallback, useState } from "preact/hooks";
import { t } from "./i18n";
import type { Api } from "./gitApi";
import { choose } from "./choose";
import { errorMessage } from "./errors";
import { ULTRACODE_COST } from "./appConst";
import { type SecurityView, setUltracode } from "./securityApi";
import { Row, Segmented } from "./SettingsControls";

type StartChoice = "off" | "on";

// ultracodeHint says what the choice shown means.
function ultracodeHint(c: StartChoice): string {
  if (c === "on") {
    return t(ULTRACODE_COST);
  }
  return t(
    "Sessions start without it. Turn it on in one from its model button or with /ultracode, or write the word ultracode in a request to use it for that task alone.",
  );
}

// UltracodeSetting is whether new sessions start with ultracode. Each session turns it on or off for
// itself, in the model switcher or with /ultracode, so this changes none of the open ones. It widens
// nothing the agent may do, so it asks for no confirmation: the hint says what it costs.
export function UltracodeSetting({
  api,
  view,
  onView,
}: {
  api: Api;
  view: SecurityView;
  onView: (v: SecurityView) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const current: StartChoice = choose(!!view.ultracode, "on", "off");
  const pick = useCallback(
    async (c: StartChoice) => {
      if (c === current) {
        return;
      }
      setBusy(true);
      setErr("");
      try {
        onView(await setUltracode(api, c === "on"));
      } catch (e) {
        setErr(errorMessage(e));
      }
      setBusy(false);
    },
    [api, onView, current],
  );
  const onPick = useCallback((c: StartChoice) => void pick(c), [pick]);
  return (
    <>
      <Row
        id="settings-ultracode"
        label={t("Ultracode in new sessions")}
        stack
        hint={ultracodeHint(current)}
      >
        <Segmented<StartChoice>
          name="settings-ultracode"
          labelledBy="settings-ultracode"
          value={current}
          onChange={onPick}
          disabled={!view.can_save || busy}
          options={[
            { value: "off", label: t("Off") },
            { value: "on", label: t("On") },
          ]}
        />
      </Row>
      {err && (
        <p
          class="settings-card-note text-xs text-danger"
          role="alert"
          data-testid="security-ultracode-error"
        >
          {err}
        </p>
      )}
    </>
  );
}
