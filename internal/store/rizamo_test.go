package store

import (
	"testing"
)

func TestRizamoSocialInboxes(t *testing.T) {
	s := newTestStore(t)
	tenant := makeTenant(t, s, "Tenant")
	d1 := makeDomain(t, s, tenant.ID, "alpha.example")
	d2 := makeDomain(t, s, tenant.ID, "beta.example")
	desk, err := s.CreateHelpdesk(testContext, Helpdesk{
		TenantID: tenant.ID, Kind: "libredesk", Name: "Desk",
		URL: "https://desk.example", APIKey: "k", APISecretEnc: "enc",
	})
	mustOK(t, err)

	acc := RizamoAccount{
		DomainID:  d1.ID,
		AccountID: "acc_1",
		ProfileID: "prof_1",
		Network:   "instagram",
		Handle:    "@alpha",
		Name:      "Alpha",
	}
	inComment := RizamoInbox{
		AccountID:        "acc_1",
		DomainID:         d1.ID,
		HelpdeskID:       desk.ID,
		Kind:             "comment",
		Name:             "Alpha Comments",
		ProvisionID:      "prov_1",
		BearerHash:       "hash_1",
		WebhookSecretEnc: "sec_1",
	}

	got1, err := s.ReserveRizamoInbox(testContext, acc, inComment)
	mustOK(t, err)
	if got1.ID == 0 || got1.Status != "provisioning" || got1.InboxID != 0 {
		t.Fatalf("unexpected reserved inbox: %+v", got1)
	}

	// Concurrent / repeated reserve for the same (account_id, kind) returns the same row.
	gotAgain, err := s.ReserveRizamoInbox(testContext, acc, RizamoInbox{
		AccountID:        "acc_1",
		DomainID:         d1.ID,
		HelpdeskID:       desk.ID,
		Kind:             "comment",
		Name:             "Different Name",
		ProvisionID:      "prov_2",
		BearerHash:       "hash_2",
		WebhookSecretEnc: "sec_2",
	})
	mustOK(t, err)
	mustEqual(t, gotAgain.ID, got1.ID)
	mustEqual(t, gotAgain.ProvisionID, "prov_1")

	// Second kind on the same account is allowed.
	gotDM, err := s.ReserveRizamoInbox(testContext, acc, RizamoInbox{
		AccountID:        "acc_1",
		DomainID:         d1.ID,
		HelpdeskID:       desk.ID,
		Kind:             "dm",
		Name:             "Alpha DMs",
		ProvisionID:      "prov_dm",
		BearerHash:       "hash_dm",
		WebhookSecretEnc: "sec_dm",
	})
	mustOK(t, err)
	if gotDM.ID == got1.ID {
		t.Fatal("expected distinct inbox id for dm kind")
	}

	// Reserving an account owned by another domain is rejected.
	_, err = s.ReserveRizamoInbox(testContext,
		RizamoAccount{DomainID: d2.ID, AccountID: "acc_1", ProfileID: "prof_2", Network: "instagram"},
		RizamoInbox{AccountID: "acc_1", DomainID: d2.ID, HelpdeskID: desk.ID, Kind: "review", Name: "R", ProvisionID: "p_r", BearerHash: "b_r", WebhookSecretEnc: "s_r"},
	)
	mustErrorIs(t, err, ErrConflict)

	// Activate and look up by id, account+kind, (helpdesk, inbox), bearer, list.
	mustOK(t, s.ActivateRizamoInbox(testContext, got1.ID, 42))

	byID, err := s.GetRizamoInbox(testContext, got1.ID)
	mustOK(t, err)
	mustEqual(t, byID.Status, "active")
	mustEqual(t, byID.InboxID, int64(42))

	byAK, err := s.GetRizamoInboxByAccountKind(testContext, "acc_1", "comment")
	mustOK(t, err)
	mustEqual(t, byAK.ID, got1.ID)

	byInbox, err := s.GetRizamoInboxByInbox(testContext, desk.ID, 42)
	mustOK(t, err)
	mustEqual(t, byInbox.ID, got1.ID)

	byBearer, err := s.GetRizamoInboxByBearer(testContext, "hash_1")
	mustOK(t, err)
	mustEqual(t, byBearer.ID, got1.ID)

	gotAcc, err := s.GetRizamoAccount(testContext, "acc_1")
	mustOK(t, err)
	mustEqual(t, gotAcc.DomainID, d1.ID)
	mustEqual(t, gotAcc.Network, "instagram")

	listD1, err := s.ListRizamoInboxes(testContext, d1.ID)
	mustOK(t, err)
	mustEqual(t, len(listD1), 2)

	listD2, err := s.ListRizamoInboxes(testContext, d2.ID)
	mustOK(t, err)
	mustEqual(t, len(listD2), 0)

	listAll, err := s.ListRizamoInboxes(testContext, 0)
	mustOK(t, err)
	mustEqual(t, len(listAll), 2)

	// Disable and delete.
	mustOK(t, s.DisableRizamoInbox(testContext, got1.ID))
	disabled, err := s.GetRizamoInbox(testContext, got1.ID)
	mustOK(t, err)
	mustEqual(t, disabled.Status, "disabled")

	mustOK(t, s.DeleteRizamoInbox(testContext, got1.ID))
	_, err = s.GetRizamoInbox(testContext, got1.ID)
	mustErrorIs(t, err, ErrNotFound)
	mustErrorIs(t, s.DeleteRizamoInbox(testContext, got1.ID), ErrNotFound)
}
