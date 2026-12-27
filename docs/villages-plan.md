# Plan: two villages

Status: steps 1 to 3 are done: two villages feed themselves and trade, and neither gets by without the other. Who may use a door is still open (under step 3). Step 4, villagers who react to players, is in progress. It was put before failed harvests on 2026-12-23, because playing felt as if nothing you did mattered. This is the first step toward [the game](game.md). Every number is a starting value.

**The question it answers:** is a society of simple villagers interesting to watch? If it is not, no amount of further features will help, and we should find that out early.

**The setup.** Two villages of about 10 NPCs each. One has good soil and no stone. The other has stone and poor soil. Villagers get hungry, work, store what they make, and carry what is left over to the other village to swap it.

**The test.** Watch it for 20 minutes without playing. Do you start to care whether a village gets through a shortage? Then join, and see whether you can change how it turns out.

## What is missing

| Need | Recommendation |
| --- | --- |
| Villagers | People controlled by the server instead of by a session. Their decisions are ordinary inputs (`sim.TickInputs`), under player IDs set aside for them, so they follow the same rules as players and the engine still sees every person as having a controller. They run inside the game server, in `internal/game`, not over HTTP as bots do. |
| Food you can carry | A count on people, like wood and seeds. Harvesting a plant gives food; eating takes it from what you carry. Eating straight from a plant stays. |
| Storage | One structure kind, the store, which holds food, wood and stone. People next to it put in and take out. |
| Exchange | A swap at a store: so much of this for so much of that, and both sides happen or neither does. No trade between two people yet. |
| A use for stone | The farming village has to want it. Beds and hearths cost stone already. If that is wanted only once, add a small steady need, such as tools or hearths that wear out. |
| Two places | A second village and ground that differs. The default world is 64x64, so it probably has to be bigger. |

## How a villager decides

No planning, only the first of these that applies:

1. In danger, or dark: go home and stay inside.
2. Hungry: eat what you carry, else from the store, else from the nearest plant.
3. Carrying something the village needs: bring it to the store.
4. Otherwise: do your job.

Jobs are **farmer** (plant and harvest), **gatherer** (wood or stone) and **trader** (carry surplus to the other village, swap, come back). A village has a simple view of what it is short of and hands out jobs by it.

**Prices follow from stock.** The fewer days of food a store holds, the more stone it wants for food. That is enough for a shortage in one village to be felt in the other.

Walking has to be solved here. AI creatures do not plan routes, and villagers must get through doors and around lakes. A shortest-path search over the map should do for 20 of them.

**They must be readable.** Clicking a villager shows their name, their job, what they are doing and why ("going to Millfield to swap stone for food"). Each village shows its stock and how many days it will last.

## Steps

Each leaves something to look at. Stop and rethink as soon as the answer is clear.

1. **One villager who lives.** They walk home at night through a door, farm the plot and eat. *Done when* one lives for 10 days unattended. **Done** (`villagers.go`, `route.go`): on each of 12 seeds a villager lives 10 days with nobody around, is never hurt, sleeps in bed every night and is never below 48% full (`VILLAGERS=1 go test ./internal/game -run TestAVillagerLives -v`). The client shows their name and what they are doing over their head, and why in the side panel or on a click.
   - **What it showed:** there is nothing for a farmer to do. Grown plants sow the gaps in the field themselves before anyone gets to them, and plants store food without limit, so one villager needs a fraction of what 30 plants give. They spend about 70% of their time just standing by the plants. Step 2 has to make a field need work and yield less, or ten farmers will stand around instead of one.
   - A villager who dies is not replaced.
2. **A village that feeds itself.** Food to carry, the store, 10 villagers with jobs, and names and reasons in the client. *Done when* it lasts 10 days, and taking away half its field visibly hurts. **Done** (`villagers.go`, `village.go`, and harvesting, carried food and stores in `internal/sim/work.go`). On 8 seeds, ten days each with nobody around (`VILLAGE=1 go test ./internal/game -run TestAVillageFeedsItself -v`): with the whole field of 40 plants nobody starves, and the store ends with food for 5 to 8 days. Predators caught 4 of the 80 villagers, all on the way back from outside. With half the field the store is as good as empty by day 10 on every seed, and on 4 of the 8 people starve from day 9 on, up to 5 of 10.
   - Plants stop growing when they are ripe, and nothing comes up by itself in a closed room, so a field is worth what people do in it.
   - Jobs follow the store: with less than 2 days of food more villagers farm, below 1 day all of them. The rest bring whatever the village has less of, wood or stone.
   - **What it showed:** nothing uses the wood and stone, so once there are 300 of each, gatherers have nothing to do. And farmers still spend about 40% of their waking hours waiting for plants to ripen. Trade (step 3) has to give both a purpose.
   - Hunger has no effect until it kills: villagers work at full speed until the day they starve. Step 5 should change that.
3. **Two villages that need each other.** The second village, traders, and prices from stock. *Done when* goods flow both ways, and cutting the road hurts both. **Done** (`villagers.go`, `village.go`, and tools in `internal/sim/work.go`). On 6 seeds, ten days each, with and without a road (`TRADE=1 go test ./internal/game -run TestVillagesNeedEachOther -v`): with the road nobody starves, and the stores end with food for 1 to 2.5 days. Millfield buys 430 to 700 stone and Cragend 450 to 530 food. Without it both stores are empty by day 10 on all 6, and people starve on all 6, from 1 to 12 of the 20.
   - **Millfield** has the whole field and nobody who can break stone. **Cragend** has rocks at hand and 26 plants instead of 40. Used-up outcrops come back anywhere on rock, so it stands where there is most of it: next to a small patch it ran out of stone. The default world is now 96x96, which leaves about 40 steps between them. A world without a place for the second has one village, which starves if it has no rocks within reach.
   - **Tools** are the steady use for stone. One takes 1 wood and 2 stone, makes harvesting and gathering 4 times as fast and lasts 240 uses. By hand ten people cannot bring in enough to live on. Players make them too (T).
   - **Prices**: a stone is worth 240 food (3.2 in the client) when both goods are as plentiful as a village wants, up to 9 times that where stone is scarce and food is not, and down to a ninth the other way round. The price at the store you visit counts.
   - **A trader** goes when the prices differ by a quarter, takes whatever fetches more over there, and stays home if there is no time to be back before dark. Nobody sells their last day of food. A village has one, or two when it is short of food or stone.
   - **What it showed:** being outside is the one danger. Predators caught 6 of 120 villagers, and a village that loses people this way never gets them back. Cragend soon has all the stone it can use, so its quarriers are often idle. A player can already empty a store or carry goods between villages, but nobody minds or thanks them.
   - **Still open: doors that belong to someone.** There are stores worth protecting now. A door opens by itself for those allowed through and stays shut for others: everyone, the village (the default), or only the owner. There is no open or closed state to forget. It needs a rule for breaking in, because today anyone can take down any door. Who may pass is decided in one place for villagers (`canPass` in `route.go`).
4. **People who notice.** Until now a player could empty a store and starve ten people, and nobody minded. *Done when* a session as a thief feels different from one as a helper: you wait for night, look who is about, or feel bad about somebody.
   - **Seeing, remembering, reacting** (`memory.go`): a villager with a clear view of a player at their village's store sees what is taken or given. Walls and doors block the view, and in the dark they see 3 cells instead of 7. A witness to a theft stops work, calls out and runs to tell others; news passes between villagers who stand together. What nobody saw is found out at the store, and suspicion falls on a player who was about, rightly or not. Each villager judges by what they know themselves, and stone, wood and food count at the village's own price. After five days it is forgotten.
   - **What measuring showed:** by day about eight people see the store, and at night nobody did, while the walls of the field kept predators off the thief. So for two days after a theft someone keeps watch in the field at night.
   - **What playing it showed** (2026-12-26): people got angry and nothing came of it, there was nowhere to buy anything, and a thief who put the loot back was thanked for it.
   - **Lasting results** (`standing.go`): a theft now counts one and a half times, so bringing the loot back does not settle it, and nobody gives thanks until it is settled. Once half the village knows someone for a thief, its doors are shut to them, nobody trades with them, whoever sees them at the store stops them, and they do not wake up there after dying. By day they are let into the storehouse if they carry something to pay with. Suspicion alone shuts nobody out.
   - **Trade for players:** anyone can swap wood or stone for food at a store, or the other way round, at the village's price, plus a markup when they buy. Wood has one now too.
   - **A storehouse with a keeper** (2026-12-26): houses stand apart, and the store has a building of its own. One villager minds it by day, and players trade with them and nobody else, so the shop is shut at night. The chest can still be reached into. In there mostly the keeper sees you, and what you hand them the whole village hears of. A keeper you robbed does not trade until you have paid.
   - **Less to read:** the side panel is gone. What you carry and can build is a bar at the bottom, trading is a window at the chest, messages fade, and names turn red or green with what people think of you. What someone is doing shows when you point at them.
   - **What the new layout changed:** nobody starved in ten days on 6 seeds with a road, though on one of them Millfield ran out of food at the end. Without a road the stores still run down to less than a day of food, but more slowly than before, and people starved on only 1 of the 6.
   - **Being liked** makes the shop cheaper, and that is its only use for now (decided 2026-12-26, instead of villagers who come along). A stranger pays one and a half times what goods are worth, someone the keeper likes a quarter more, and someone they trust a tenth more. What the shop pays is the same for everyone.
   - **Left out for now:** eating and harvesting in the field is free to all. The villages do not tell each other what a player did. A player who leaves and joins again is a stranger, but one who dies is not.
5. **Something goes wrong.** Harvests fail now and then. Villagers go hungry, work less, and leave for the other village or die. *Done when* runs from different seeds end differently.
6. **Watch it, then play it.** Write down what happened in game.md, dull parts included, and decide what comes next from that.

## Rules to loosen

- **Protecting the village** (`keepVillage` in `village.go`) stops anyone from building or taking things there. Residents need to, and a village that nothing can happen to has no story.
- **The plot that always regrows** has to be able to fail.
- **Animal population floors** can stay for now. Villages are what is being tested.

## Not in this plan

- Money, fighting between people, laws, families and births. Each waits for a reason; see [the order](game.md#how-a-civilization-grows).
- Language models.
- Keeping the world across restarts. It is needed soon after, but a 20-minute test does not need it. When it comes, what villagers remember has to be saved with the world.
- New animals, terrain or building materials.
- Replay, distributed runs and load tests for villagers.
