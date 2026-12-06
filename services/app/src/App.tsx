// The app's frame: the head with What's new, Hilfe and the feedback button on every
// screen, Spielen, Wann kann ich? and Plätze, and the screens by path
// (react-router); each screen starts with its PageHead. On a
// phone Spielen, Wann kann ich?, Plätze and Mehr (Neuigkeiten, Hilfe, Einladen) sit
// in the kit's tab bar at the bottom instead (standards/frontend/navigation.md;
// Wann kann ich? a tab of its own, Seb 2026-10-29; Spielen first and
// Plätze before Mehr, Seb 2026-10-30). The
// page Einladen is Seb's alone; members invite into their groups.
import { FeedbackButton, FeedbackLayer, YourNotes } from "@burgstaller/web/feedback";
import { Icon } from "@burgstaller/web/icons";
import { TabBar } from "@burgstaller/web/nav";
import { InstallHint, UpdateNote } from "@burgstaller/web/pwa";
import { useQuery } from "@tanstack/react-query";
import { useEffect, type ReactNode } from "react";
import { Link, Navigate, Route, Routes, useLocation } from "react-router";
import { api, call } from "./api/client";
import { Availability, MyVenues, MyVenuesLine, useMyVenues } from "./availability/Availability";
import { Courts } from "./courts/Courts";
import { AskGroup } from "./games/AskGroup";
import { BestFits } from "./games/BestFits";
import { Credit } from "./games/Credit";
import { KontoPage } from "./games/Konto";
import { kontoNote, useKonto } from "./games/konto";
import { Fits } from "./games/Fits";
import { Game } from "./games/Game";
import { Upcoming } from "./games/Upcoming";
import { Propose } from "./games/Propose";
import { Owed } from "./games/Pay";
import { Waiting, WaitingCount } from "./games/Waiting";
import { GroupSettings } from "./groups/Group";
import { Groups, NewGroup } from "./groups/Groups";
import { Play, PlayGroup, Profile } from "./groups/Play";
import { WhoCanLink, WhoCanPage } from "./groups/WhoCan";
import { FirstSteps } from "./help/FirstSteps";
import { Help } from "./help/Help";
import { Welcome } from "./help/Welcome";
import { useKeepPush } from "./push/push";
import { Notifications } from "./push/Notifications";
import { PushCard } from "./push/PushCard";
import { Invitations } from "./invitations/Invitations";
import { MORE, More } from "./More";
import { link } from "./ui";
import { WhatsNew } from "./whatsnew/WhatsNew";
import { WhatsNewCard } from "./whatsnew/WhatsNewCard";
import { useReleaseNotes } from "./whatsnew/useReleaseNotes";

const APP = "Padel Kärnten";
// The tab Wann kann ich?: a clock, which the kit's set has not.
const CLOCK = ["M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18", "M12 7v5l3 2"];

export function App() {
  const { pathname: path, search, hash, key } = useLocation();
  useEffect(() => {
    window.scrollTo(0, 0);
  }, [path]);
  const me = useQuery({
    queryKey: ["me"],
    queryFn: () => call(api.GET("/api/v1/me")),
    retry: false,
  });
  const canInvite = me.data?.canInvite ?? false;
  const konto = useKonto(path === "/more");
  const { unread, markRead } = useReleaseNotes();
  // Someone new sees the welcome once, whatever they opened, and then what
  // they opened (docs/design/help.md). The Hilfe and their notes stay open.
  const newHere = me.data?.welcomed === false;
  const welcomeFirst = newHere && !["/welcome", "/help", "/feedback"].includes(path);
  // Opening the app at its bare address, someone in a group starts on
  // Spielen, where what waits for them is (Seb, 2026-10-29); anyone else,
  // and a tap on Plätze later, stays on the courts. "default" is the
  // router's key for the entry the app opened on.
  const opening = path === "/" && key === "default";
  const groups = useQuery({
    queryKey: ["groups"],
    queryFn: async () => (await call(api.GET("/api/v1/groups"))).items,
    retry: false,
  });
  // Someone in a group can propose a free court to it from Plätze.
  const inGroup = groups.data?.some((g) => g.how === "member") ?? false;
  // Plätze shows only the venues one chose, if any (Seb, 2026-10-30).
  const only = useMyVenues();
  const toPlay = opening && inGroup;
  const deciding = opening && groups.isPending;
  useKeepPush();
  // Spielen, at /play and at /groups/:id: the games slice's parts in the
  // groups slice's page.
  const spielen = {
    start: <FirstSteps />,
    waiting: (invites: ReactNode, n: number) => <Waiting invites={invites} invited={n} />,
    games: (
      <>
        <PushCard where="play" />
        <Owed />
        <Upcoming />
        <BestFits />
      </>
    ),
    parts: (id: number, name: string) => ({
      propose: <Propose group={id} name={name} />,
      games: (
        <>
          <WhoCanLink group={id} />
          <Waiting group={id} />
          <Owed group={id} />
          <Upcoming key={id} group={id} />
        </>
      ),
    }),
    badge: (id: number) => <WaitingCount group={id} />,
  };
  const playing = ["/play", "/groups", "/availability", "/games"].some((p) => path.startsWith(p));
  const when = path === "/availability";

  return (
    <div className="mx-auto max-w-3xl px-4 pt-[env(safe-area-inset-top)]">
      <header className="pt-6 pb-2">
        <div className="flex items-start justify-between gap-3">
          <Link
            to="/"
            className="text-[clamp(1.4rem,5vw,2.1rem)] leading-tight font-semibold tracking-tight"
          >
            Padel Kärnten
          </Link>
          <div className="flex shrink-0 items-center gap-0.5">
            {canInvite && path !== "/invites" && (
              <Link to="/invites" className={`${link} hidden px-1.5 text-sm md:inline`}>
                Einladen
              </Link>
            )}
            {path !== "/whats-new" && (
              <Link to="/whats-new" className={`${link} hidden px-1.5 text-sm md:inline`}>
                Neuigkeiten
              </Link>
            )}
            {path !== "/help" && (
              <Link
                to="/help"
                aria-label="Hilfe"
                title="Hilfe"
                className="hidden h-11 w-11 shrink-0 items-center justify-center rounded-full text-ink-muted hover:bg-hover hover:text-ink md:inline-flex"
              >
                <Icon name="info" size={22} />
              </Link>
            )}
            <FeedbackButton />
          </div>
        </div>
        {/* The sections, in the order of the tab bar on a phone (Seb,
            2026-11-06), without Mehr, whose pages sit in the head here. */}
        <nav className="mt-3 hidden gap-1 rounded-xl bg-sunken p-1 md:flex" aria-label="Bereiche">
          {[
            { to: "/play", label: "Spielen", on: playing && !when },
            { to: "/availability", label: "Wann kann ich?", on: when },
            { to: "/", label: "Plätze", on: path === "/" },
          ].map((tab) => (
            <Link
              key={tab.to}
              to={tab.to}
              aria-current={tab.on ? "page" : undefined}
              className="flex h-9 flex-1 items-center justify-center rounded-lg text-sm font-semibold text-ink-muted aria-[current=page]:bg-card aria-[current=page]:text-ink aria-[current=page]:shadow-sm"
            >
              {tab.label}
            </Link>
          ))}
        </nav>
      </header>
      {/* The card stays on the two first screens only, so it never pushes
          the others down (Seb, 2026-10-29); Mehr and Neuigkeiten in the head say
          the rest. */}
      {["/", "/play"].includes(path) && !newHere && <WhatsNewCard />}
      {welcomeFirst ? (
        <Navigate to={`/welcome?next=${encodeURIComponent(path + search + hash)}`} replace />
      ) : toPlay ? (
        <Navigate to="/play" replace />
      ) : deciding ? (
        <div aria-busy="true" aria-label="Lädt" />
      ) : (
        <Routes>
          <Route
            path="/"
            element={
              <Courts
                only={only}
                ask={
                  inGroup ? (slot, close) => <AskGroup slot={slot} onClose={close} /> : undefined
                }
              />
            }
          />
          {/* Seb sees the page; anyone else lands on the courts. */}
          <Route path="/invites" element={canInvite ? <Invitations /> : <Courts only={only} />} />
          {/* The page's address until 2026-10-28; links to it keep working. */}
          <Route path="/einladen" element={<Navigate to="/invites" replace />} />
          <Route path="/play" element={<Play {...spielen} />} />
          <Route path="/groups" element={<Groups />} />
          <Route path="/groups/new" element={<NewGroup />} />
          {/* A member's group is Spielen with it chosen (Seb, 2026-11-18). */}
          <Route path="/groups/:id" element={<PlayGroup {...spielen} />} />
          <Route path="/groups/:id/fits" element={<Fits venues={<MyVenuesLine />} />} />
          <Route path="/groups/:id/who-can" element={<WhoCanPage />} />
          <Route path="/groups/:id/settings" element={<GroupSettings />} />
          <Route path="/games/:id" element={<Game notify={<PushCard where="game" />} />} />
          <Route path="/availability" element={<Availability />} />
          <Route
            path="/more"
            element={
              <More
                unread={unread.length}
                canInvite={canInvite}
                name={me.data?.name}
                konto={kontoNote(konto.data?.balances)}
                credit={<Credit owner={canInvite} />}
                venues={<MyVenues />}
              />
            }
          />
          <Route path="/konto" element={<KontoPage />} />
          <Route path="/profile" element={<Profile />} />
          <Route path="/notifications" element={<Notifications />} />
          <Route path="/whats-new" element={<WhatsNew />} />
          <Route path="/help" element={<Help />} />
          <Route path="/welcome" element={<Welcome onWelcome={() => void markRead()} />} />
          <Route path="/feedback" element={<YourNotes app={APP} />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      )}
      <FeedbackLayer
        app={APP}
        release={import.meta.env.VITE_COMMIT}
        path={path}
        notesHref="/feedback"
      />
      {path !== "/welcome" && (
        <TabBar
          link={Link}
          label="Bereiche"
          dotLabel="neu"
          tabs={[
            { to: "/play", label: "Spielen", icon: "calendar", on: playing && !when },
            { to: "/availability", label: "Wann kann ich?", icon: CLOCK, on: when },
            { to: "/", label: "Plätze", icon: "pin", on: path === "/" },
            {
              to: "/more",
              label: "Mehr",
              icon: "more",
              on: MORE.includes(path),
              dot: unread.length > 0,
            },
          ]}
        />
      )}
      <UpdateNote label="Eine neue Version ist da." />
      <div className="mt-4 pb-4">
        <InstallHint app={APP} />
      </div>
    </div>
  );
}
