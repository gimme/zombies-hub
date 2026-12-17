// e2e/game/bo2/steer-t5.gsc - the game tests', never the server's: what steer.gsc beside it is for Black Ops II's
// games, for a game of Black Ops on Plutonium (t6.ts: steer), whose scripts are its campaign's. The zombies stay away
// from the start, so the players go down only when the test says. Each command is a dvar that the script reads and
// clears:
//
//   set steer_down all       downs every player who is up
//   set steer_door <name>    has the player pay for the door nearest to the start of the map's list, as the level has
//                            a player who buys it: zombies_steer: <name> paid <points> at a door
//   set steer_pay <name>     has the player pay as much where no door is: zombies_steer: <name> paid <points>
//   set steer_egg 1          finishes the map's easter egg, as the map does at the end of it
//   set steer_report 1       prints a line of each player's, then how many they are, as steer.gsc does
#include maps\_utility;
#include common_scripts\utility;

init()
{
	level thread steer_watch();
}

// The dvar's value, which it then clears: "" when it has none.
steer_take( dvar )
{
	value = getdvar( dvar );

	if ( value != "" )
		setdvar( dvar, "" );

	return value;
}

steer_watch()
{
	level endon( "end_game" );

	for ( ;; )
	{
		wait 0.25;

		// the round's zombies spawn while the flag is set (maps/_zombiemode.gsc: round_spawning)
		if ( isdefined( level.flag ) && isdefined( level.flag["spawn_zombies"] ) && level.flag["spawn_zombies"] )
			flag_clear( "spawn_zombies" );

		down = steer_take( "steer_down" );

		if ( down != "" )
			level thread steer_down();

		name = steer_take( "steer_door" );

		if ( name != "" )
			level thread steer_pay( name, true );

		name = steer_take( "steer_pay" );

		if ( name != "" )
			level thread steer_pay( name, false );

		if ( steer_take( "steer_egg" ) != "" )
			level thread steer_egg();

		if ( steer_take( "steer_report" ) != "" )
			level thread steer_report();
	}
}

steer_up( player )
{
	return player.sessionstate == "playing" && !player maps\_laststand::player_is_in_laststand();
}

steer_down()
{
	players = get_players();
	n = 0;

	for ( i = 0; i < players.size; i++ )
	{
		if ( !steer_up( players[i] ) )
			continue;

		players[i] dodamage( players[i].health + 1000, players[i].origin );
		n++;
	}

	printf( "zombies_steer: downed " + n + " of all" );
}

steer_pay( name, at_door )
{
	doors = getentarray( "zombie_door", "targetname" );
	players = get_players();

	for ( i = 0; i < players.size; i++ )
	{
		player = players[i];

		if ( tolower( player.playername ) != tolower( name ) )
			continue;

		door = doors[0];
		cost = door.zombie_cost;
		player.score = cost;
		from = player.origin;
		where = "";

		if ( at_door )
		{
			// the level ends a player whom it finds outside the map for seconds: they are back in a moment
			player setorigin( door.origin );
			wait 0.1;
			where = " at a door";
		}

		player maps\_zombiemode_score::minus_to_player_score( cost );
		player setorigin( from );
		printf( "zombies_steer: " + player.playername + " paid " + cost + where );
	}
}

// Ascension's map has a function of its own for the end of its easter egg, by name, as only that map has the script.
steer_egg()
{
	if ( getdvar( "mapname" ) == "zombie_cosmodrome" )
		level thread [[ getFunction( "maps/zombie_cosmodrome_eggs", "wait_for_gersh_vox" ) ]]();
	else if ( getdvar( "mapname" ) == "zombie_coast" )
		level notify( "coast_easter_egg_achieved" );
	else if ( getdvar( "mapname" ) == "zombie_temple" )
		level notify( "temple_sidequest_achieved" );
	else if ( getdvar( "mapname" ) == "zombie_moon" )
		level notify( "moon_sidequest_big_bang_achieved" );
}

steer_report()
{
	players = get_players();

	for ( i = 0; i < players.size; i++ )
	{
		state = "down";

		if ( steer_up( players[i] ) )
			state = "up";

		printf( "zombies_steer: " + players[i].playername + " team none " + state + " human score " + players[i].score );
	}

	started = "waits";

	if ( isdefined( level.flag ) && isdefined( level.flag["all_players_spawned"] ) && level.flag["all_players_spawned"] )
		started = "started";

	printf( "zombies_steer: reported " + players.size + " players, the level " + started );
}
