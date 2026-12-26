# The game

> A small living world where villages of NPCs farm, trade, go hungry and fight over what they need, and you are one person in it who can change how it goes.

This is the direction since 2026-12-18. SimWorld began as a deterministic engine, with the game as a way to learn system design. Now the game is the goal, and the engine is what it is built with. What was built before, with its measurements, is in [game-history.md](game-history.md).

**Next:** the [two-village prototype](villages-plan.md).

## What makes it worth playing

Gathering, walls, farming and beds are in every survival game. They are not the point here. The point is **a society that runs without you**: people with needs, who live somewhere, want things they do not have, and react to what others do. Trade, money and conflict should come from that, not from a script.

A feature earns its place if it does at least one of these:

1. It makes the villages more interesting to watch.
2. It gives the player a new way to affect them.

"Other survival games have it" is not a reason.

## Who it is for

**One to eight players in a world full of NPCs.** It has to be fun alone, because a world that needs a crowd is empty until it has one. Multiplayer already works and stays. Scaling past a group of friends is not a goal until the game is fun.

The player is one person among the villagers, under the same rules: they get hungry, carry little, and can farm, trade, steal, help or lead. They are not a god with an overview.

## How a civilization grows

Each step comes from a need the one before it creates. Don't start one until the last is interesting to watch and to play in.

1. **Villagers.** They eat, work, sleep and store food. A village can do well or badly.
2. **Trade.** Villages have different land, so each has something the other needs. First barter, one thing for another.
3. **Scarcity and conflict.** A bad harvest leaves a village to pay more, beg, steal or move away. Conflict has a cause that players can see and do something about.
4. **Money.** It comes when barter gets in the way, because the person who has what you want does not want what you have. Added sooner, it is only a score.
5. **Ownership, reputation and law.** Whose field it is, who is trusted, who decides, and what happens to people who break the rules.

These are the few deep systems. The cap is on their number, not on what players do with them.

**Reactions come before the rest of this order** (decided 2026-12-23). A player can do anything only if it matters to someone: villagers see what a player does, remember it, tell each other and act on it. That is a small part of step 5, taken early because it connects the others. The actions stay few and general (take, give, block, ask), and what they lead to comes from shortage, ownership and memory together. Taking from a village is allowed, and has consequences.

## What has to be true

- **Things can be lost.** Today population floors bring animals back, trees regrow and the village cannot be touched. If nothing can go wrong, nothing matters. A village must be able to fail, and stay failed until someone does something about it.
- **A closed home stays safe from animals.** Danger comes from outside and from shortage, not from a wolf in the bedroom. Whether people may break in is still open.
- **You can see why.** A player who finds an empty village should be able to learn what happened to it. Villagers who can say what they are doing and what they lack are worth more than cleverer ones who cannot.
- **Simple villagers first.** Needs, a job and a few rules. Language models are not planned until the rules have been tried and found dull; if they come, they are for talk and slow decisions, never for each step.

## How we work on it

**Playable first.** Build the smallest version that can be watched or played, look at it, then decide. A mechanic that is not interesting is removed, not polished.

**Determinism is no longer a requirement.** Exact replay, matching hashes and distributed workers were goals of the engine project. Game work does not have to preserve them. What stays, because the game needs it:

| Keep | Why |
| --- | --- |
| Ticks that finish or change nothing | A bug must not leave a half-changed world |
| Checkpoints | A civilization has to survive a restart |
| Worlds and random choices from a seed | The same situation can be looked at twice |
| Rules checked in one place, for players and NPCs alike | Nobody can cheat, and NPCs play the same game |

The working rules that follow from this are in [CLAUDE.md](../CLAUDE.md).

## What exists

All of this is in and works; details are in the history file.

- A server and a browser client with several players, and [bots](game-history.md#load-tests) to load it.
- [People](game-history.md#people) with hunger and [hearts](game-history.md#hearts-and-meals), who hunt and are hunted.
- [Day and night](game-history.md#day-and-night), [water](game-history.md#water), meadows, woods and rocky ground.
- Wood and [stone](game-history.md#stone), walls, [doors](game-history.md#doors), [beds](game-history.md#rooms-and-beds) and hearths.
- [Planting](game-history.md#planting) and [cooking](game-history.md#cooking). A person needs a small field to live on, so food is already worth something.
- [Two villages of ten](villages-plan.md#steps). Farmers, woodcutters and quarriers work, fill a shared store and live off it. Anyone can harvest, put things into a store or take them out, so a player can feed a village or starve it.
- [Trade](villages-plan.md#steps): stone makes tools, tools wear out, and one village has the stone while the other has the food. Traders walk between them, and what a stone is worth follows from what is in each store.

- [Villagers who notice](villages-plan.md#steps) what players take from their store and give to it, tell each other, and say so.

Missing for a society: shortages that villages react to, consequences that last, newcomers to replace the dead, and a world that survives a restart.

## Open decisions

- **Whether people can hurt each other**, and what follows.
- **What death means** for a villager and for a player. Do villages grow by births, by arrivals, or both?
- **Who owns things.** The prototype gets by with "this store belongs to this village".
- **What a player works toward:** wealth, standing in a village, a village of their own, or whatever they like. Better answered after watching people play.
- **Whether the world runs while nobody is on.** It makes the world feel alive, and can also ruin it overnight.
