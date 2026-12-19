package main

import (
	"errors"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

func checkTCP(ip string, port int) bool {
	log.Println("Should be checking the tcp port")
	return true
}

func checkTeam(ip net.IP) (string, error) {
	url := "http://" + ip.String()
	res, err := http.Get(url)
	if err != nil {
		return "", errors.New("Error trying to retrieve " + url + ": " + err.Error())
	}
	body, err := ioutil.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		return "", errors.New("Error trying to read body from " + url + ": " + err.Error())
	}
	teamMatch := teamRe.FindStringSubmatch(string(body))
	if len(teamMatch) != 2 {
		// FIXME maybe this shouldn't be an error
		// return "", errors.New("Team name too short")
		return "", nil
	}
	return teamMatch[1], nil
}

func checkVictims() {
	// Snapshot the victim list under the lock; slow HTTP checks and VM
	// power operations run outside it.
	victimsMu.RLock()
	snapshot := make(map[string]*victim, len(victims))
	for i, v := range victims {
		cp := *v
		snapshot[i] = &cp
	}
	victimsMu.RUnlock()

	// check victims
	for i := range snapshot {
		logger := log.New(os.Stderr, "["+snapshot[i].Name+"] ", log.LstdFlags)
		if snapshot[i].State == StateCrashed {
			// Start the VM if it has crashed
			snapshot[i].State = StateOffline
			snapshot[i].VM.Start()
			victimsMu.Lock()
			*victims[i] = *snapshot[i]
			victimsMu.Unlock()
			continue
		}

		// If the victim is a VM that hasn't checked in in a while,
		//logger.Printf("Last seen: %s\n", snapshot[i].LastSeen)
		if snapshot[i].LastSeen.Add(scoreinterval * 3).Before(time.Now()) {
			logger.Printf("Last seen: %s\n", snapshot[i].LastSeen)
			// Mark it as crashed and reset it
			if snapshot[i].State == StateRunning {
				logger.Println("Marking as crashed")
				snapshot[i].State = StateCrashed
				snapshot[i].VM.Poweroff()
				victimsMu.Lock()
				*victims[i] = *snapshot[i]
				victimsMu.Unlock()
				continue
			}
		}

		team, err := checkTeam(snapshot[i].IP)
		if err != nil {
			snapshot[i].State = StateOffline
			logger.Printf("Error checking: %s\n", err)
			victimsMu.Lock()
			*victims[i] = *snapshot[i]
			victimsMu.Unlock()
			continue
		}
		snapshot[i].State = StateRunning
		if team == "" {
			snapshot[i].Controller = "<none>"
			logger.Printf("uncontrolled\n")
			victimsMu.Lock()
			*victims[i] = *snapshot[i]
			victimsMu.Unlock()
			continue
		}
		snapshot[i].Controller = team
		victimsMu.Lock()
		if cur, ok := victims[i]; ok {
			*cur = *snapshot[i]
		}
		Events = append(Events, &Event{
			Team:   team,
			Type:   EventPlantFlag,
			Victim: i,
			When:   time.Now(),
		})
		victimsMu.Unlock()
		logger.Printf("controlled by %s\n", team)
	}
}
