package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const noodles = "masala-noodles"

var menuID = regexp.MustCompile("^[a-z0-9][a-z0-9-]{0,63}$")

func serviceDate() string {
	if calendar.rolling {
		return calendar.date
	}
	return windows[0][:8]
}
func menuKey(id string) string { return "MENU#" + serviceDate() + "#" + id }

type details struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Image       string `json:"image"`
	Price       int64  `json:"pricePaise"`
	Diet        string `json:"dietaryLabel"`
}
type inventory struct {
	Limit    int64 `json:"limit"`
	Accepted int64 `json:"accepted"`
	Manual   bool  `json:"manualAvailable"`
	Archived bool  `json:"archived"`
	Revision int64 `json:"revision"`
}
type dish struct {
	ID      string `json:"itemId"`
	Version int64  `json:"itemVersion"`
	details
	*inventory
	Remaining int64 `json:"remaining"`
	Available bool  `json:"available"`
}

func (d dish) row() item {
	return item{"pk": str(menuKey(d.ID)), "itemId": str(d.ID), "serviceDate": str(serviceDate()), "itemVersion": number(d.Version),
		"name": str(d.Name), "description": str(d.Description), "image": str(d.Image), "pricePaise": number(d.Price), "dietaryLabel": str(d.Diet),
		"dailyLimit": number(d.Limit), "accepted": number(d.Accepted), "revision": number(d.Revision),
		"manualAvailable": &types.AttributeValueMemberBOOL{Value: d.Manual}, "archived": &types.AttributeValueMemberBOOL{Value: d.Archived}}
}
func readDish(row item) (dish, bool) {
	manual, m := row["manualAvailable"].(*types.AttributeValueMemberBOOL)
	archived, a := row["archived"].(*types.AttributeValueMemberBOOL)
	if !m || !a || value(row, "serviceDate") != serviceDate() {
		return dish{}, false
	}
	d := dish{ID: value(row, "itemId"), Version: integer(row, "itemVersion"),
		details:   details{value(row, "name"), value(row, "description"), value(row, "image"), integer(row, "pricePaise"), value(row, "dietaryLabel")},
		inventory: &inventory{integer(row, "dailyLimit"), integer(row, "accepted"), manual.Value, archived.Value, integer(row, "revision")}}
	d.Remaining = d.Limit - d.Accepted
	d.Available = d.Manual && !d.Archived && d.Remaining > 0
	return d, menuID.MatchString(d.ID) && value(row, "pk") == menuKey(d.ID) && d.Version > 0 && d.Accepted >= 0 && d.Remaining >= 0 && d.Revision >= 0 && d.Price >= 0 && d.Name != ""
}
func (s store) seedMenu(ctx context.Context) error {
	rows, err := s.scan(ctx)
	if err != nil {
		return err
	}
	if err := s.ensurePickupClaims(ctx, rows); err != nil {
		return err
	}
	counts := map[string]int64{}
	for _, row := range rows {
		if strings.HasPrefix(value(row, "pk"), "BOOKING#") && strings.HasPrefix(value(row, "slotId"), serviceDate()+"-") {
			counts[bookedItem(row).ItemID]++
		}
	}
	// Carry forward the last configured menu, including archived items,
	// with fresh daily stock. Conditional writes preserve existing edits.
	latest := ""
	for _, row := range rows {
		date := value(row, "serviceDate")
		if strings.HasPrefix(value(row, "pk"), "MENU#") && date < serviceDate() && date > latest {
			latest = date
		}
	}
	if latest != "" {
		for _, row := range rows {
			if !strings.HasPrefix(value(row, "pk"), "MENU#"+latest+"#") {
				continue
			}
			id := value(row, "itemId")
			row["pk"] = str(menuKey(id))
			row["serviceDate"] = str(serviceDate())
			row["accepted"] = number(counts[id])
			if err := s.insertDish(ctx, row); err != nil {
				return err
			}
		}
		return nil
	}
	for id, info := range map[string]details{
		noodles:         {"Masala Noodles", "Hot noodles with masala and vegetables", "", 6000, "Veg"},
		"steamed-momos": {"Steamed Momos", "Steamed vegetable dumplings", "", 8000, "Veg"},
		"hot-chocolate": {"Hot Chocolate", "Warm milk and cocoa", "", 5000, "Veg"},
	} {
		d := dish{ID: id, Version: 1, details: info, inventory: &inventory{Limit: max(20, counts[id]), Accepted: counts[id], Manual: true, Revision: 1}}
		if err := s.insertDish(ctx, d.row()); err != nil {
			return err
		}
	}
	return nil
}
func (s store) insertDish(ctx context.Context, row item) error {
	_, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: &s.table, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var exists *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &exists) {
		return err
	}
	return nil
}
func (f *fair) menu(ctx context.Context, w http.ResponseWriter) {
	rows, _, err := f.dashboardRows(ctx, true)
	if err != nil {
		fail(w, 503, "Could not refresh menu")
		return
	}
	items := []dish{}
	for _, row := range rows {
		if !strings.HasPrefix(value(row, "pk"), menuKey("")) {
			continue
		}
		d, ok := readDish(row)
		if !ok {
			fail(w, 503, "Invalid menu data")
			return
		}
		if roles[owner(ctx)] != "canteen" {
			if d.Archived {
				continue
			}
			d.inventory = nil
		}
		items = append(items, d)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	respond(w, 200, map[string]any{"serviceDate": serviceDate(), "stallId": "frostbite", "items": items})
}

type menuEdit struct {
	ServiceDate string  `json:"serviceDate,omitempty"`
	ActionID    string  `json:"actionId"`
	Revision    *int64  `json:"revision"`
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Image       *string `json:"image"`
	Price       *int64  `json:"pricePaise"`
	Diet        *string `json:"dietaryLabel"`
	Limit       *int64  `json:"limit"`
	Manual      *bool   `json:"manualAvailable"`
	Archived    *bool   `json:"archived"`
}

func menuError(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"status": code, "error": code})
}

// A single audit namespace prevents UUID reuse across images, menu and queue actions.
type mutation struct {
	id, action, target, fingerprint string
}

func (m mutation) replay(ctx context.Context, f *fair, w http.ResponseWriter) bool {
	row, err := f.read(ctx, "AUDIT#"+owner(ctx)+"#"+m.id)
	if err != nil {
		menuError(w, 503, "RETRY_SAME_ACTION")
		return true
	}
	if row == nil {
		return false
	}
	if value(row, "fingerprint") != m.fingerprint {
		menuError(w, 409, "ACTION_ID_CONFLICT")
		return true
	}
	respond(w, 200, json.RawMessage(value(row, "response")))
	return true
}
func (m mutation) save(ctx context.Context, f *fair, w http.ResponseWriter, put *types.Put, change string, response any) {
	body, _ := json.Marshal(response)
	audit := key("AUDIT#" + owner(ctx) + "#" + m.id)
	audit["actor"] = str(owner(ctx))
	audit["action"] = str(m.action)
	audit["target"] = str(m.target)
	audit["change"] = str(change)
	audit["fingerprint"] = str(m.fingerprint)
	audit["at"] = number(time.Now().UnixMilli())
	audit["response"] = str(string(body))
	_, err := f.db.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{Put: put}, {Put: &types.Put{TableName: &f.table, Item: audit, ConditionExpression: aws.String("attribute_not_exists(pk)")}},
	}})
	changed(ctx, m.target, value(audit, "pk"))
	if err == nil {
		respond(w, 200, response)
		return
	}
	if m.replay(ctx, f, w) {
		return
	}
	var canceled *types.TransactionCanceledException
	if errors.As(err, &canceled) && len(canceled.CancellationReasons) == 2 && aws.ToString(canceled.CancellationReasons[0].Code) == "ConditionalCheckFailed" {
		menuError(w, 409, "STALE_REVISION")
		return
	}
	menuError(w, 503, "RETRY_SAME_ACTION")
}

func (f *fair) editMenu(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) {
	var in menuEdit
	if !parse(w, r, &in) {
		return
	}
	create := r.Method == "POST"
	if in.Name == nil && in.Description == nil && in.Image == nil && in.Price == nil && in.Diet == nil && in.Limit == nil && in.Manual == nil && in.Archived == nil {
		menuError(w, 400, "INVALID_ITEM")
		return
	}
	if !uuid.MatchString(in.ActionID) || (!create && (!menuID.MatchString(id) || in.Revision == nil)) ||
		create && (in.Revision != nil || in.Name == nil || in.Price == nil || in.Diet == nil || in.Limit == nil) {
		menuError(w, 400, "INVALID_ITEM")
		return
	}
	action := "menu.edit"
	if create {
		id = in.ActionID
		action = "menu.create"
	}
	payload, _ := json.Marshal(in)
	m := mutation{in.ActionID, action, menuKey(id), action + "/" + id + "/" + string(payload)}
	if m.replay(ctx, f, w) {
		return
	}
	if (calendar.rolling || in.ServiceDate != "") && in.ServiceDate != serviceDate() {
		menuError(w, 409, "SERVICE_DATE_CHANGED")
		return
	}
	d := dish{ID: id, inventory: &inventory{Manual: true}}
	put := &types.Put{TableName: &f.table, ConditionExpression: aws.String("attribute_not_exists(pk)")}
	if !create {
		row, err := f.read(ctx, m.target)
		if err != nil {
			menuError(w, 503, "RETRY_SAME_ACTION")
			return
		}
		if row == nil {
			menuError(w, 404, "ITEM_NOT_FOUND")
			return
		}
		var ok bool
		d, ok = readDish(row)
		if !ok {
			menuError(w, 503, "INVALID_MENU_DATA")
			return
		}
		if d.Revision != *in.Revision {
			if !m.replay(ctx, f, w) {
				menuError(w, 409, "STALE_REVISION")
			}
			return
		}
		put.ConditionExpression = aws.String("revision = :rev")
		put.ExpressionAttributeValues = item{":rev": number(d.Revision)}
	}
	before, _ := json.Marshal(d)
	previous := d.details
	if in.Name != nil {
		d.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		d.Description = strings.TrimSpace(*in.Description)
	}
	if in.Diet != nil {
		d.Diet = strings.TrimSpace(*in.Diet)
	}
	if in.Price != nil {
		d.Price = *in.Price
	}
	if in.Limit != nil {
		d.Limit = *in.Limit
	}
	if in.Manual != nil {
		d.Manual = *in.Manual
	}
	if in.Archived != nil {
		d.Archived = *in.Archived
	}
	if in.Image != nil {
		d.Image = *in.Image
	}
	if d.Name == "" || len(d.Name) > 120 || len(d.Description) > 600 || d.Diet == "" || len(d.Diet) > 60 || d.Price < 0 || d.Price > 10000000 || d.Limit < 0 || d.Limit > 1000000 {
		menuError(w, 400, "INVALID_ITEM")
		return
	}
	if d.Limit < d.Accepted {
		menuError(w, 409, "LIMIT_BELOW_ACCEPTED")
		return
	}
	if d.Image != "" && in.Image != nil {
		if !imagePath.MatchString(d.Image) {
			menuError(w, 400, "INVALID_IMAGE")
			return
		}
		row, err := f.read(ctx, "IMAGE#"+d.Image)
		if err != nil {
			menuError(w, 503, "RETRY_SAME_ACTION")
			return
		}
		if row == nil {
			menuError(w, 400, "INVALID_IMAGE")
			return
		}
	}
	if d.details != previous {
		d.Version++
	}
	d.Revision++
	put.Item = d.row()
	d, _ = readDish(put.Item)
	after, _ := json.Marshal(d)
	if create {
		before = []byte("null")
	}
	m.save(ctx, f, w, put, fmt.Sprintf("%s -> %s", before, after), d)
}
