// Mehr: on a phone, what is not one of the two halves of the app sits
// behind the tab bar's third tab, as on iOS (Seb, 2026-10-28). Each row
// is a page of its own; wide screens reach the same pages from the head.
// Dein Name comes first, then the pages; under them the venues one drives
// to (Seb, 2026-10-30). Mitteilungen is a page of its own (Seb,
// 2026-11-04), with this browser's switch and the kinds of message.
// Gruppen finden moved to Spielen's chip + Gruppe (Seb, 2026-11-18).
import { Icon } from "@burgstaller/web/icons";
import type { IconName } from "@burgstaller/web/icons";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { card } from "./ui";
import { PageHead } from "./PageHead";

/** The pages the tab Mehr stands for, so it is marked on them too. */
export const MORE = [
  "/more",
  "/whats-new",
  "/help",
  "/feedback",
  "/invites",
  "/profile",
  "/notifications",
  "/konto",
];

export function More({
  unread,
  canInvite,
  name,
  konto,
  credit,
  venues,
}: {
  unread: number;
  canInvite: boolean;
  name?: string;
  /** What one owes or is owed in all, beside Konto (games/konto.ts). */
  konto?: string;
  /** Seb's Spielguthaben at Padel Ten, under the pages (games/Credit.tsx). */
  credit?: ReactNode;
  venues?: ReactNode;
}) {
  const rows: { to: string; label: string; icon: IconName; note?: string }[] = [
    { to: "/profile", label: "Dein Name", icon: "pencil", note: name || undefined },
    { to: "/konto", label: "Konto", icon: "list", note: konto },
    { to: "/notifications", label: "Mitteilungen", icon: "chat" },
    {
      to: "/whats-new",
      label: "Neuigkeiten",
      icon: "sparkle",
      note: unread > 0 ? `${unread} ungelesen` : undefined,
    },
    { to: "/help", label: "Hilfe", icon: "info" },
    { to: "/feedback", label: "Dein Feedback", icon: "feedback" },
    ...(canInvite ? [{ to: "/invites", label: "Einladen", icon: "mail" as const }] : []),
  ];
  return (
    <main>
      <PageHead title="Mehr">Dein Name, deine Plätze, Mitteilungen und alles Weitere.</PageHead>
      <ul className={`${card} m-0 list-none divide-y divide-line p-0`}>
        {rows.map((row) => (
          <li key={row.to}>
            <Link
              to={row.to}
              className="flex min-h-(--size-control-touch) items-center gap-3 px-4 py-3 text-ink hover:bg-hover"
            >
              <Icon name={row.icon} size={22} className="text-accent-text" />
              <span className="flex-1 font-medium">{row.label}</span>
              {row.note && (
                <span className="rounded-full bg-accent-subtle px-2 py-0.5 text-[13px] font-semibold text-accent-text">
                  {row.note}
                </span>
              )}
            </Link>
          </li>
        ))}
      </ul>
      {credit}
      {venues}
    </main>
  );
}
