-- Each computer's access token is bound to its certificate and pause as
-- well as its id and address: the program seals the tokens anew as this
-- migration applies, in its transaction (store.rebinds).
UPDATE sealing SET version = 3;
