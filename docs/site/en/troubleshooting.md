# If something does not work
Find the cause, step by step.

## First look

1. Windows app: **Overview** → **Problems and solutions**. Terminal: **Health**. Both name the cause and what helps.
2. `proxkube doctor` checks access, storage, addresses and DNS.
3. `proxkube audit` looks at the whole cluster and changes nothing.

## The installation failed

Start it again. proxkube has removed the VMs of the failed attempt. If your computer went off in the middle, the next start finds the unfinished VMs and removes them. It never touches VMs it has not made itself.

Common reasons:

- **An address is taken.** Choose addresses outside of the DHCP range of your router.
- **Not enough memory.** Use fewer or smaller VMs.
- **The computer does not reach the VMs.** It has to be in the same network or have a way there.

## An app does not open

1. Does it run? See **Architecture** in the Windows app, or `proxkube status`.
2. Does its name exist? `nslookup photos.example.com`
3. Have you opened it too early? See [A new address does not open](domain#a-new-address-does-not-open).
4. Look into the logs: page **Logs**, or `proxkube logs traefik`.

## "No storage" or a pod that waits

Usually there is no room for another copy. Look at Longhorn, free some space or lower the number of copies.

## An update broke an app

- Apps from the catalog go back by themselves, if a [backup target](backup) is set.
- Apps that follow Git: [take the change back](gitops#take-it-back).
- Otherwise bring it back from the backup.

## Ask for help

Create a report in the Windows app under **Settings**. It leaves out passwords as far as proxkube recognizes them, but look through it before you share it. Then open an [issue on GitHub](https://github.com/MarcelSchindel/proxkube/issues).
